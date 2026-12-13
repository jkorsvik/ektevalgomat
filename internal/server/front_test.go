package server

import (
	"html"
	"html/template"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/analysis"
	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
	"github.com/jkorsvik/ektevalgomat/web"
)

func TestBuildFrontReceiptsDerivesLiveValues(t *testing.T) {
	ds := data.Store
	r := buildFrontReceipts(ds)

	if r.PartyCount != len(ds.Parties) || r.PartyCount != 9 {
		t.Errorf("PartyCount = %d, want %d (9)", r.PartyCount, len(ds.Parties))
	}

	// Card 1 — live SSB finance year and totals across all 9 parties.
	years := data.FinanceYears()
	if len(years) == 0 {
		t.Fatal("data.FinanceYears() returned no years")
	}
	wantYear := years[len(years)-1]
	if r.FinanceYear != wantYear {
		t.Errorf("FinanceYear = %q, want %q", r.FinanceYear, wantYear)
	}
	var sumIncome, sumState int64
	for _, p := range ds.Parties {
		if f, ok := data.FinanceFor(p.ID, wantYear); ok {
			if f.Income != nil {
				sumIncome += *f.Income
			}
			if f.StateSupport != nil {
				sumState += *f.StateSupport
			}
		}
	}
	if r.FinanceTotalMill != formatMillGrouped(sumIncome) {
		t.Errorf("FinanceTotalMill = %q, want %q", r.FinanceTotalMill, formatMillGrouped(sumIncome))
	}
	if r.FinanceStateMill != formatMillGrouped(sumState) {
		t.Errorf("FinanceStateMill = %q, want %q", r.FinanceStateMill, formatMillGrouped(sumState))
	}
	if strings.Contains(r.FinanceTotalMill, ".") || strings.Contains(r.FinanceStateMill, ".") {
		t.Errorf("Finance totals must use Norwegian comma decimal: total=%q state=%q", r.FinanceTotalMill, r.FinanceStateMill)
	}

	// Card 2 — live utsagn-01 Innst. 135 S (2025–2026) + cross-block split + Ap/Høyre roll-call agreement.
	if r.LobbyStatementNumber != 1 {
		t.Errorf("LobbyStatementNumber = %d, want 1", r.LobbyStatementNumber)
	}
	if r.LobbyDoc != "Innst. 135 S (2025–2026)" {
		t.Errorf("LobbyDoc = %q, want %q", r.LobbyDoc, "Innst. 135 S (2025–2026)")
	}
	if r.LobbyVoteDate != "21.04.2026" {
		t.Errorf("LobbyVoteDate = %q, want %q", r.LobbyVoteDate, "21.04.2026")
	}
	var wantFor, wantMot int
	for _, p := range ds.Parties {
		cell := scoring.ComputeCell(ds, "utsagn-01", p.ID)
		if cell.PartyPosition == nil {
			continue
		}
		name := frontPartyProseName(p)
		if *cell.PartyPosition > 0 {
			wantFor++
			if !strings.Contains(r.LobbyForText, name) {
				t.Errorf("LobbyForText %q missing %q", r.LobbyForText, name)
			}
		} else if *cell.PartyPosition < 0 {
			wantMot++
			if !strings.Contains(r.LobbyMotText, name) {
				t.Errorf("LobbyMotText %q missing %q", r.LobbyMotText, name)
			}
		}
	}
	if r.LobbyForCount != wantFor || r.LobbyMotCount != wantMot {
		t.Errorf("Lobby split counts = %d for / %d mot, want %d / %d", r.LobbyForCount, r.LobbyMotCount, wantFor, wantMot)
	}
	if r.CrossPairPct <= 0 || r.CrossPairPct >= 100 || r.CrossPairCompared == "" {
		t.Errorf("CrossPair stats look invalid: label=%q pct=%d compared=%q", r.CrossPairLabel, r.CrossPairPct, r.CrossPairCompared)
	}

	// Card 3 — live 2027 rammevedtak + 6 single-party alternative budgets.
	bf := data.BudgetFrames2027Data()
	if r.BudgetYear != bf.Year || r.BudgetYear != 2027 {
		t.Errorf("BudgetYear = %d, want %d (2027)", r.BudgetYear, bf.Year)
	}
	if r.BudgetVoteFor != bf.Vote.For || r.BudgetVoteMot != bf.Vote.Mot {
		t.Errorf("Budget vote = %d–%d, want %d–%d", r.BudgetVoteFor, r.BudgetVoteMot, bf.Vote.For, bf.Vote.Mot)
	}
	if r.BudgetVoteFor != 52 || r.BudgetVoteMot != 49 {
		t.Errorf("Budget vote = %d–%d, want 52–49", r.BudgetVoteFor, r.BudgetVoteMot)
	}
	wantDelta := formatMrdRounded(bf.Totals.Values["vedtatt"].ChangeKr)
	if r.BudgetVedtattDelta != wantDelta || strings.Contains(r.BudgetVedtattDelta, ".") {
		t.Errorf("BudgetVedtattDelta = %q, want %q (comma decimal)", r.BudgetVedtattDelta, wantDelta)
	}
	if r.BudgetAltCount != 6 || len(r.BudgetAltParties) != 6 {
		t.Fatalf("BudgetAltCount = %d (%v), want 6", r.BudgetAltCount, r.BudgetAltParties)
	}
	for _, short := range []string{"FrP", "H", "KrF", "V", "SV", "MDG"} {
		if !strings.Contains(r.BudgetAltText, short) {
			t.Errorf("BudgetAltText %q missing %q", r.BudgetAltText, short)
		}
	}

	// Verify startup state precomputes the exact same frontReceipts once.
	st := initStartupState(ds)
	if st.frontReceipts.FinanceYear != r.FinanceYear ||
		st.frontReceipts.LobbyDoc != r.LobbyDoc ||
		st.frontReceipts.BudgetVoteFor != r.BudgetVoteFor ||
		st.frontReceipts.CrossPairPct != r.CrossPairPct {
		t.Errorf("initStartupState frontReceipts drifted from buildFrontReceipts: got %+v, want %+v", st.frontReceipts, r)
	}
}

func TestFrontPageHasThreeReceiptCardsAndFolgPengeneEntry(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", w.Code)
	}
	body := w.Body.String()

	// Must never regress to the old Innst. 250 S factual typo.
	if strings.Contains(body, "Innst. 250 S") {
		t.Error("GET / still contains factual typo \"Innst. 250 S\"; must cite Innst. 135 S (2025–2026)")
	}
	if !strings.Contains(body, "Innst. 135 S (2025–2026)") {
		t.Error("GET / missing correct Innst. 135 S (2025–2026) citation")
	}

	// Anti-bilateral framing + 3-card receipt grid.
	if !strings.Contains(body, "Norge har ni partier, ikke to leire") {
		t.Error("GET / missing anti-bilateral receipt strip heading")
	}
	if !strings.Contains(body, `class="front-receipts"`) {
		t.Error("GET / missing .front-receipts 3-card grid")
	}
	if got := strings.Count(body, `class="front-receipt-card"`); got != 3 {
		t.Errorf("GET / has %d .front-receipt-card elements, want 3", got)
	}

	// Links to the 3 receipt destinations and /folg-pengene in .front-actions.
	for _, want := range []string{
		`href="/penger"`,
		`href="/utsagn/1"`,
		`href="/budsjett#rammevedtak-2027"`,
		`href="/folg-pengene"`,
		`Følg pengene på 60 sekunder`,
		`href="#quiz-frame"`,
		`href="/utforsk"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / missing %q", want)
		}
	}

	// Verify /folg-pengene link sits inside .front-actions alongside Start & Utforsk.
	actionsRe := regexp.MustCompile(`(?s)<div class="front-actions">(.*?)</div>`)
	actionsMatch := actionsRe.FindStringSubmatch(body)
	if actionsMatch == nil {
		t.Fatal("GET / missing .front-actions container")
	}
	for _, want := range []string{`href="#quiz-frame"`, `href="/utforsk"`, `href="/folg-pengene"`} {
		if !strings.Contains(actionsMatch[1], want) {
			t.Errorf(".front-actions missing %q", want)
		}
	}

	// Card 1 — live SSB year & totals across all 9 parties.
	years := data.FinanceYears()
	if len(years) == 0 {
		t.Fatal("data.FinanceYears() returned no years")
	}
	latestYear := years[len(years)-1]
	var sumIncome, sumState int64
	for _, p := range data.Store.Parties {
		if f, ok := data.FinanceFor(p.ID, latestYear); ok {
			if f.Income != nil {
				sumIncome += *f.Income
			}
			if f.StateSupport != nil {
				sumState += *f.StateSupport
			}
		}
	}
	wantTotalMill := formatMillGrouped(sumIncome)
	wantStateMill := formatMillGrouped(sumState)
	for _, want := range []string{
		latestYear,
		wantTotalMill + " mill. kr",
		wantStateMill + " mill. kr",
		"fagbevegelse",
		"næringsliv",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / Card 1 missing live finance datum %q", want)
		}
	}

	// Card 2 — live utsagn-01 cross-block split + cross-block roll-call agreement stat.
	for _, p := range data.Store.Parties {
		cell := scoring.ComputeCell(data.Store, "utsagn-01", p.ID)
		if cell.PartyPosition == nil {
			continue
		}
		name := frontPartyProseName(p)
		if !strings.Contains(body, name) {
			t.Errorf("GET / Card 2 missing party %q from live utsagn-01 split", name)
		}
	}
	partyIDs := make([]string, 0, len(data.Store.Parties))
	for _, p := range data.Store.Parties {
		partyIDs = append(partyIDs, p.ID)
	}
	pairs := analysis.VoteAgreement(data.Votes(), partyIDs, 100)
	var apHPct int
	foundApH := false
	for _, pair := range pairs {
		if (pair.A == "ap" && pair.B == "h") || (pair.A == "h" && pair.B == "ap") {
			apHPct = int(math.Round(pair.Pct()))
			foundApH = true
			break
		}
	}
	if !foundApH {
		t.Fatal("Ap/Høyre pair not found in data.Votes()")
	}
	wantApHPct := strconv.Itoa(apHPct) + " %"
	if !strings.Contains(body, wantApHPct) {
		t.Errorf("GET / Card 2 missing live Ap/Høyre roll-call agreement %q", wantApHPct)
	}

	// Card 3 — live 2027 rammevedtak (52 for – 49 mot, +12,0 mrd. kr, 6 single-party alts).
	// html/template escapes "+" as &#43;, so check the unescaped rendered text.
	plain := html.UnescapeString(body)
	bf := data.BudgetFrames2027Data()
	wantDelta := formatMrdRounded(bf.Totals.Values["vedtatt"].ChangeKr)
	for _, want := range []string{
		strconv.Itoa(bf.Year),
		strconv.Itoa(bf.Vote.For) + " for",
		strconv.Itoa(bf.Vote.Mot) + " mot",
		wantDelta + " mrd. kr",
		"FrP", "H", "KrF", "V", "SV", "MDG",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("GET / Card 3 missing live 2027 budget datum %q", want)
		}
	}

	// Existing front-page DOM IDs and progressive enhancement must remain 100% intact.
	for _, want := range []string{
		`class="no-js"`,
		`/static/js/no-js.js`,
		`id="quiz-frame"`,
		`id="storage-note"`,
		`id="quiz-root"`,
		`id="noscript-links"`,
		`id="ektevalgomat-data"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / missing required front-page hook %q", want)
		}
	}

	// Zero inline style= attributes, zero on*= attributes, zero executable inline <script> tags.
	if regexp.MustCompile(`(?i)\bstyle\s*=`).MatchString(body) {
		t.Error("GET / must not contain inline style= attributes")
	}
	if regexp.MustCompile(`(?i)\bon[a-z]+\s*=`).MatchString(body) {
		t.Error("GET / must not contain inline on*= event attributes")
	}
	scriptTagRe := regexp.MustCompile(`(?i)<script\b([^>]*)>`)
	for _, m := range scriptTagRe.FindAllStringSubmatch(body, -1) {
		attrs := strings.ToLower(m[1])
		isExternal := strings.Contains(attrs, "src=")
		isJSONData := strings.Contains(attrs, `type="application/json"`)
		if !isExternal && !isJSONData {
			t.Errorf("GET / contains executable inline <script%s>", m[1])
		}
	}

	// Zero dot-decimals in rendered text outside JSON payload (ignoring DD.MM.YYYY dates and AGPL-3.0 licence token).
	withoutPayload := regexp.MustCompile(`(?s)<script id="ektevalgomat-data"[^>]*>.*?</script>`).ReplaceAllString(body, "")
	textOnly := regexp.MustCompile(`<[^>]+>`).ReplaceAllString(withoutPayload, " ")
	textClean := regexp.MustCompile(`\b\d{2}\.\d{2}\.\d{4}\b`).ReplaceAllString(textOnly, "")
	textClean = strings.ReplaceAll(textClean, "AGPL-3.0", "")
	if found := regexp.MustCompile(`\b\d+\.\d+\b`).FindAllString(textClean, -1); len(found) > 0 {
		t.Errorf("GET / prints dot-decimal numbers instead of Norwegian comma decimals: %v", found)
	}

	// Every internal #fragment link on / (except client-side #dim-/#utsagn- quiz anchors) must resolve.
	hrefRe := regexp.MustCompile(`href="([^"]*#[^"]*)"`)
	baseURL, _ := url.Parse("/")
	for _, m := range hrefRe.FindAllStringSubmatch(body, -1) {
		u, err := url.Parse(m[1])
		if err != nil || u.Scheme != "" || u.Host != "" {
			continue
		}
		res := baseURL.ResolveReference(u)
		frag := res.Fragment
		if res.Path == "/" && (strings.HasPrefix(frag, "dim-") || strings.HasPrefix(frag, "utsagn-")) {
			continue
		}
		target := res.Path
		if target == "" {
			target = "/"
		}
		tw := httptest.NewRecorder()
		srv.ServeHTTP(tw, httptest.NewRequest("GET", target, nil))
		if tw.Code != http.StatusOK {
			t.Errorf("fragment target %s returned %d", target, tw.Code)
			continue
		}
		idRe := regexp.MustCompile(`id=["']` + regexp.QuoteMeta(frag) + `["']`)
		if !idRe.MatchString(tw.Body.String()) {
			t.Errorf("GET / links to %s#%s, but id=%q does not exist on %s", target, frag, frag, target)
		}
	}
}

func TestFrontPageCTAAboveReceiptsNoCountContradictionAndSingleHeadline(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", w.Code)
	}
	body := w.Body.String()

	// Primary actions must appear above the 3-card receipt strip so mobile
	// visitors see "Start valgomaten" above the fold.
	actionsIdx := strings.Index(body, `class="front-actions"`)
	receiptsIdx := strings.Index(body, `class="front-receipts-wrap"`)
	if actionsIdx < 0 || receiptsIdx < 0 {
		t.Fatalf("missing front sections: actions=%d receipts=%d", actionsIdx, receiptsIdx)
	}
	if actionsIdx > receiptsIdx {
		t.Errorf("GET /: .front-actions (idx %d) appears after .front-receipts-wrap (idx %d); primary CTA must sit above receipt cards", actionsIdx, receiptsIdx)
	}

	// Front page <h1> must carry the headline rather than repeating the brand bar verbatim.
	h1Re := regexp.MustCompile(`<h1[^>]*>([^<]+)</h1>`)
	h1Match := h1Re.FindStringSubmatch(body)
	if h1Match == nil {
		t.Fatal("GET / missing <h1>")
	}
	if strings.TrimSpace(h1Match[1]) == "Ekte valgomat" {
		t.Errorf("GET / repeats brand bar verbatim as <h1>Ekte valgomat</h1>; use the front-page headline as <h1>")
	}

	// Avoid contradicting "Alle (58 utsagn)" inside the quiz when some statements have no coded positions.
	uncomp := uncomparableStatements(data.Store)
	if len(uncomp) > 0 {
		contradiction := "alle " + strconv.Itoa(len(data.Store.Statements)) + " utsagn"
		if strings.Contains(body, contradiction) {
			t.Errorf("GET / prints %q while %d statements have no coded party positions", contradiction, len(uncomp))
		}
	}

	// Receipt card CTAs must bind the trailing arrow with a non-breaking space so it cannot orphan onto a new line.
	receiptCTARe := regexp.MustCompile(`(?s)<p class="front-receipt-cta">(.*?)</p>`)
	ctas := receiptCTARe.FindAllStringSubmatch(body, -1)
	if len(ctas) != 3 {
		t.Fatalf("GET / has %d .front-receipt-cta elements, want 3", len(ctas))
	}
	for i, m := range ctas {
		if !strings.Contains(m[1], "&nbsp;<span") && !strings.Contains(m[1], "\u00a0<span") {
			t.Errorf("GET / receipt CTA %d does not glue arrow with non-breaking space: %s", i+1, strings.TrimSpace(m[1]))
		}
	}
}

func TestFrontPageNeverSkipsHeadingLevelsAndLoadsRommetCSS(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", w.Code)
	}
	body := w.Body.String()

	if !strings.Contains(body, `rommet.css`) {
		t.Error("GET / should load rommet.css so .rom-dot-* party dots render in ephemeral inline results")
	}

	withoutScripts := regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`).ReplaceAllString(body, "")
	headingRe := regexp.MustCompile(`(?i)<h([1-6])\b[^>]*>`)
	matches := headingRe.FindAllStringSubmatch(withoutScripts, -1)
	if len(matches) < 2 {
		t.Fatalf("GET / found only %d headings; guard proved nothing", len(matches))
	}
	prev := 0
	for i, m := range matches {
		lvl, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("parse heading level %q: %v", m[1], err)
		}
		if i == 0 && lvl != 1 {
			t.Errorf("GET / first heading is h%d, want h1", lvl)
		}
		if prev > 0 && lvl > prev+1 {
			t.Errorf("GET / skips heading level: h%d followed by h%d", prev, lvl)
		}
		prev = lvl
	}
}

func TestFrontNowStripSingularInflectionsForDayOne(t *testing.T) {
	ds := data.Store
	tmpl := template.Must(template.New("index.html.tmpl").Funcs(template.FuncMap{
		"year":               currentYear,
		"asset":              withVersion,
		"coreNav":            coreNavLinks,
		"isNavDropdownPath":  isNavDropdownPath,
		"exploreMenu":        exploreMenuGroups,
		"metaNav":            metaNavLinks,
		"dimSlug":            dimSlug,
		"dimQuestion":        dimQuestion,
		"coreStatementBuilt": func() int { return coreStatementBuilt(ds) },
		"issueURL":           issueURL,
	}).ParseFS(web.Templates, "templates/index.html.tmpl", "templates/partials.tmpl"))

	vm := struct {
		Meta             pageMeta
		SnapshotDate     string
		PayloadJSON      template.JS
		Statements       int
		StatementList    []data.Statement
		Parties          int
		DimensionRows    []dimensionCoverage
		AllDimensionRows []dimensionCoverage
		AddendumCount    int
		NoPosition       []data.Statement
		Receipts         frontReceipts
	}{
		Meta:         meta("Test", "Test", "/"),
		SnapshotDate: SnapshotDate,
		Receipts: withFrontNowInflections(frontReceipts{
			NowSession:    "2026-2027",
			NowVotes:      1,
			NowDeviations: 1,
			NowProposals:  1,
			NowQuestions:  1,
			NowAudits:     1,
		}),
	}

	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "index.html.tmpl", vm); err != nil {
		t.Fatalf("execute index.html.tmpl: %v", err)
	}
	rendered := squash(html.UnescapeString(buf.String()))
	for _, bad := range []string{
		"1 delte voteringer",
		"1 nye forslag",
		"1 skriftlige spørsmål",
		"1 kontrollrapporter",
	} {
		if strings.Contains(rendered, bad) {
			t.Errorf("index.html.tmpl with count=1 rendered ungrammatical %q", bad)
		}
	}
	for _, want := range []string{
		"1 delt votering",
		"1 avvik fra partilinjen",
		"1 nytt forslag",
		"1 skriftlig spørsmål",
		"1 kontrollrapport",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("index.html.tmpl with count=1 missing singular %q", want)
		}
	}

	if got := formatFrontNowSummary(0, 0, 0, 0, 0); got != "0 delte voteringer, 0 avvik fra partilinjen, 0 nye forslag, 0 skriftlige spørsmål og 0 kontrollrapporter." {
		t.Errorf("formatFrontNowSummary(0...) = %q", got)
	}
	if got := formatFrontNowSummary(1, 1, 1, 1, 1); got != "1 delt votering, 1 avvik fra partilinjen, 1 nytt forslag, 1 skriftlig spørsmål og 1 kontrollrapport." {
		t.Errorf("formatFrontNowSummary(1...) = %q", got)
	}
	if got := formatFrontNowSummary(2, 3, 4, 5, 6); got != "2 delte voteringer, 3 avvik fra partilinjen, 4 nye forslag, 5 skriftlige spørsmål og 6 kontrollrapporter." {
		t.Errorf("formatFrontNowSummary(2...) = %q", got)
	}
}
