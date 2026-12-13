package server

import (
	"html"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/web"
)

func TestNaRouteRendersFiveVerifiedSectionsFor20262027(t *testing.T) {
	srv := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/na", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /na status = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET /na Content-Type = %q, want text/html", ct)
	}

	raw := w.Body.String()
	body := html.UnescapeString(raw)
	flat := squash(body)

	// Single H1, explore contract, related questions, valid heading levels, strict CSP, table-scroll.
	if got := strings.Count(raw, "<h1"); got != 1 {
		t.Errorf("GET /na has %d <h1> elements, want 1", got)
	}
	if !strings.Contains(raw, "<h1>Hva skjer nå på Stortinget</h1>") {
		t.Error("GET /na missing <h1>Hva skjer nå på Stortinget</h1>")
	}
	for _, want := range []string{
		`<main id="main-content"`,
		`<a class="skip-link" href="#main-content">`,
		`<footer class="site">`,
		`class="footer-links"`,
		`Spørsmålet:`,
		`Kilden:`,
		`Det som mangler:`,
		`Alle spørsmål`,
		`Relaterte spørsmål:`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /na missing %q", want)
		}
	}

	if strings.Contains(strings.ToLower(raw), "<script") {
		t.Error("GET /na must not emit <script> tags")
	}
	if regexp.MustCompile(`(?i)\bstyle\s*=`).MatchString(raw) {
		t.Error("GET /na must not contain inline style= attributes")
	}
	if regexp.MustCompile(`(?i)\bon[a-z]+\s*=`).MatchString(raw) {
		t.Error("GET /na must not contain inline on*= attributes")
	}

	// Heading levels must never skip (h1 -> h2 -> h3).
	headingRe := regexp.MustCompile(`<h([1-6])\b[^>]*>`)
	var levels []int
	for _, hm := range headingRe.FindAllStringSubmatch(raw, -1) {
		levels = append(levels, int(hm[1][0]-'0'))
	}
	if len(levels) < 6 || levels[0] != 1 {
		t.Fatalf("GET /na unexpected heading sequence: %v", levels)
	}
	for i := 1; i < len(levels); i++ {
		if levels[i]-levels[i-1] > 1 {
			t.Errorf("GET /na skipped heading level h%d -> h%d in %v", levels[i-1], levels[i], levels)
		}
	}

	// Every <table class="data-table"> must sit immediately inside <div class="table-scroll">.
	tableRe := regexp.MustCompile(`<table\b[^>]*class="[^"]*\bdata-table\b`)
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		if tableRe.MatchString(line) {
			prev := ""
			if i > 0 {
				prev = lines[i-1]
			}
			if !strings.Contains(prev, `class="table-scroll"`) {
				t.Errorf("GET /na line %d <table class=\"data-table\"> not immediately inside .table-scroll", i+1)
			}
		}
	}

	// Zero dot-decimals in rendered text.
	dotDecRe := regexp.MustCompile(`>[-−]?[0-9]+\.[0-9]+<`)
	if found := dotDecRe.FindAllString(raw, -1); len(found) > 0 {
		t.Errorf("GET /na prints dot-decimal cells: %v", found)
	}

	// Section 1: 25 newest non-unanimous 2026-2027 votes sorted newest Date/VoteringID DESC.
	var nonUnan []data.Vote
	for _, v := range data.Votes() {
		if !v.Unanimous && v.Session == "2026-2027" {
			nonUnan = append(nonUnan, v)
		}
	}
	sort.Slice(nonUnan, func(i, j int) bool {
		if nonUnan[i].Date != nonUnan[j].Date {
			return nonUnan[i].Date > nonUnan[j].Date
		}
		return nonUnan[i].VoteringID > nonUnan[j].VoteringID
	})
	if len(nonUnan) < 25 {
		t.Fatalf("expected >= 25 non-unanimous 2026-2027 votes, got %d", len(nonUnan))
	}
	if !strings.Contains(flat, itoa(len(nonUnan))) {
		t.Errorf("GET /na missing total non-unanimous 2026-2027 votes count %d", len(nonUnan))
	}
	newestVote := nonUnan[0]
	oldestShownVote := nonUnan[24]
	for _, v := range []data.Vote{newestVote, oldestShownVote} {
		title := strings.TrimSpace(v.SakTitle)
		if title == "" {
			title = strings.TrimSpace(v.Forslag)
		}
		if !strings.Contains(flat, title) {
			t.Errorf("GET /na missing 2026-2027 vote title %q", title)
		}
		if v.SakID != "" {
			wantURL := "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + v.SakID
			if !strings.Contains(raw, wantURL) {
				t.Errorf("GET /na missing Stortinget sak link %s", wantURL)
			}
		}
	}
	if got := strings.Count(raw, `class="na-vote-card"`); got != 25 {
		t.Errorf("GET /na renders %d .na-vote-card items, want 25", got)
	}

	// Section 2: 51 RecentDeviations across 35 MPs, newest 20 shown with /person/{id}#stemmegivning for sitting MPs.
	type devRec struct {
		personID   string
		hasDossier bool
		dev        data.PersonVoteDeviation
	}
	var allDevs []devRec
	devMPs := map[string]bool{}
	for pid, pv := range data.PersonVoteSummary().Persons {
		_, hasDossier := data.PersonByID(pid)
		for _, d := range pv.RecentDeviations {
			allDevs = append(allDevs, devRec{personID: pid, hasDossier: hasDossier, dev: d})
			devMPs[pid] = true
		}
	}
	sort.Slice(allDevs, func(i, j int) bool {
		if allDevs[i].dev.Date != allDevs[j].dev.Date {
			return allDevs[i].dev.Date > allDevs[j].dev.Date
		}
		if allDevs[i].dev.VoteringID != allDevs[j].dev.VoteringID {
			return allDevs[i].dev.VoteringID > allDevs[j].dev.VoteringID
		}
		return allDevs[i].personID < allDevs[j].personID
	})
	if len(allDevs) != 51 || len(devMPs) != 35 {
		t.Fatalf("expected 51 recent deviations across 35 MPs, got %d across %d", len(allDevs), len(devMPs))
	}
	for _, want := range []string{"51", "35", "Siste avvik fra partilinjen"} {
		if !strings.Contains(flat, want) {
			t.Errorf("GET /na missing deviation summary %q", want)
		}
	}
	for _, dr := range allDevs[:20] {
		if dr.hasDossier {
			wantDevLink := `/person/` + dr.personID + `#stemmegivning`
			if !strings.Contains(raw, wantDevLink) {
				t.Errorf("GET /na missing sitting MP deviation link %s", wantDevLink)
			}
			break
		}
	}
	if strings.Contains(raw, `href="/person/TERKOL`) {
		t.Error("GET /na linked substitute TERKOL to /person/TERKOL (would 404)")
	}
	if got := strings.Count(raw, `class="na-deviation-row"`); got != 20 {
		t.Errorf("GET /na renders %d .na-deviation-row items, want 20", got)
	}

	// Section 3: newest 15 2026-2027 proposals + newest 15 written questions.
	props2627 := data.ProposalsForSession("2026-2027")
	if len(props2627) < 15 {
		t.Fatalf("expected >= 15 2026-2027 proposals, got %d", len(props2627))
	}
	if !strings.Contains(flat, props2627[0].Reference) || !strings.Contains(flat, props2627[14].Reference) {
		t.Errorf("GET /na missing newest 15 2026-2027 proposals (%s / %s)", props2627[0].Reference, props2627[14].Reference)
	}
	if got := strings.Count(raw, `class="na-proposal-row"`); got != 15 {
		t.Errorf("GET /na renders %d .na-proposal-row items, want 15", got)
	}
	// Sitting proposer KJT (Kjersti Toppe) linked, non-sitting substitute OHJ NOT linked to 404.
	if !strings.Contains(raw, `href="/person/KJT"`) {
		t.Error("GET /na missing sitting proposer link href=\"/person/KJT\"")
	}
	if strings.Contains(raw, `href="/person/OHJ"`) {
		t.Error("GET /na linked non-sitting substitute OHJ to /person/OHJ (would 404)")
	}

	qs := data.QuestionsSummary().Questions
	sort.SliceStable(qs, func(i, j int) bool {
		if qs[i].Date != qs[j].Date {
			return qs[i].Date > qs[j].Date
		}
		if qs[i].Number != qs[j].Number {
			return qs[i].Number > qs[j].Number
		}
		return qs[i].ID > qs[j].ID
	})
	if len(qs) < 15 {
		t.Fatalf("expected >= 15 written questions, got %d", len(qs))
	}
	if !strings.Contains(flat, qs[0].Title) || !strings.Contains(raw, qs[0].URL) {
		t.Errorf("GET /na missing newest written question %q", qs[0].Title)
	}
	if got := strings.Count(raw, `class="na-question-row"`); got != 15 {
		t.Errorf("GET /na renders %d .na-question-row items, want 15", got)
	}

	// Section 4: Riksrevisjonen reports separating riksrevisjonen.no (10) vs Stortinget Dokument 3 (11).
	audits := data.AuditReports()
	if len(audits) != 21 {
		t.Fatalf("expected 21 audit reports, got %d", len(audits))
	}
	if !strings.Contains(flat, audits[0].Title) || !strings.Contains(raw, audits[0].URL) {
		t.Errorf("GET /na missing latest audit report %q", audits[0].Title)
	}
	for _, want := range []string{"riksrevisjonen.no", "Dokument 3", "10", "11"} {
		if !strings.Contains(flat, want) {
			t.Errorf("GET /na audits section missing source distinction %q", want)
		}
	}

	// Section 5: Verv register history diff (2026-10-30..2026-12-12) with /person/{id} links.
	hist := data.RegisterHistoryDiff()
	if len(hist.ComparedBetween) != 2 {
		t.Fatal("expected RegisterHistoryDiff.ComparedBetween to have 2 dates")
	}
	for _, want := range []string{
		hist.ComparedBetween[0],
		hist.ComparedBetween[1],
		itoa(hist.Counts.RolesNew),
		itoa(hist.Counts.RolesEnded),
		itoa(hist.Counts.RolesCarried),
		`href="/person/ANDERI"`,
		`href="/person/PAMB"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /na missing verv history datum %q", want)
		}
	}
}

func TestNaDiscoveryWiringFrontPageNavAndSitemap(t *testing.T) {
	srv := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. Front page has compact "Hva skjer på Stortinget nå?" link to /na while preserving 3 receipt cards.
	front := bodyOf(t, srv, "/")
	if !strings.Contains(front, `href="/na"`) {
		t.Error("GET / missing link href=\"/na\"")
	}
	if !strings.Contains(front, "Hva skjer på Stortinget nå?") {
		t.Error("GET / missing \"Hva skjer på Stortinget nå?\" strip/card")
	}
	if got := strings.Count(front, `class="front-receipt-card"`); got != 3 {
		t.Errorf("GET / .front-receipt-card count = %d, want 3", got)
	}

	// 2. /na sits in Utforsk dropdown, NOT in core top-level nav.
	navRe := regexp.MustCompile(`(?s)<nav aria-label="Hovedmeny">(.*?)</nav>`)
	m := navRe.FindStringSubmatch(front)
	if m == nil {
		t.Fatal("missing <nav aria-label=\"Hovedmeny\">")
	}
	navHTML := m[1]
	detailsIdx := strings.Index(navHTML, `<details class="nav-explore">`)
	if detailsIdx < 0 {
		t.Fatal("missing <details class=\"nav-explore\">")
	}
	if strings.Contains(navHTML[:detailsIdx], `href="/na"`) {
		t.Error("/na must sit inside Utforsk dropdown, not top-level core nav")
	}
	if !strings.Contains(navHTML[detailsIdx:], `href="/na"`) {
		t.Error("/na missing from <details class=\"nav-explore\"> dropdown")
	}

	// 3. On /na itself, Utforsk dropdown marks is-current and /na has single aria-current="page".
	naBody := bodyOf(t, srv, "/na")
	if !strings.Contains(naBody, `<summary class="is-current">Utforsk</summary>`) {
		t.Error("GET /na: Utforsk summary missing class=\"is-current\"")
	}
	if !strings.Contains(naBody, `<a href="/na" aria-current="page">`) {
		t.Error("GET /na: nav link missing aria-current=\"page\"")
	}
	if got := strings.Count(naBody, `aria-current="page"`); got != 1 {
		t.Errorf("GET /na has %d aria-current=\"page\", want 1", got)
	}

	// 4. Sitemap and OG metadata for /na.
	sm := bodyOf(t, srv, "/sitemap.xml")
	if !strings.Contains(sm, "<loc>"+siteBase+"/na</loc>") {
		t.Error("/sitemap.xml missing /na")
	}
	if !strings.Contains(naBody, `<link rel="canonical" href="`+siteBase+`/na">`) {
		t.Error("GET /na missing canonical link")
	}
	if !strings.Contains(naBody, `<meta property="og:image" content="`+siteBase+`/og/na.png">`) {
		t.Error("GET /na missing og:image pointing to /og/na.png")
	}
}

func TestNaSingularCountInflectionsForDayOne(t *testing.T) {
	tmpl := template.Must(template.New("na.html.tmpl").Funcs(template.FuncMap{
		"year":              currentYear,
		"asset":             withVersion,
		"coreNav":           coreNavLinks,
		"isNavDropdownPath": isNavDropdownPath,
		"exploreMenu":       exploreMenuGroups,
		"metaNav":           metaNavLinks,
		"explore":           exploreInfo,
		"urlPathEscape":     url.PathEscape,
	}).ParseFS(web.Templates, "templates/na.html.tmpl", "templates/partials.tmpl"))

	view := withNaInflections(naView{
		Meta:                 naMeta(),
		SnapshotDate:         SnapshotDate,
		RegisterDate:         "2026-12-12",
		Session:              "2026-2027",
		NonUnanimousCount:    1,
		VotesShown:           1,
		DeviationTotal:       1,
		DeviationMPCount:     1,
		DeviationsShown:      1,
		ProposalSessionTotal: 1,
		ProposalsShown:       1,
		QuestionTotal:        1,
		QuestionsShown:       1,
		AuditTotal:           2,
		AuditRRCount:         1,
		AuditStortingCount:   1,
		HistoryFrom:          "2026-10-30",
		HistoryTo:            "2026-12-12",
		HistoryPeople:        1,
		HistoryNewCount:      1,
		HistoryEndedCount:    1,
		HistoryCarriedCount:  1,
	})

	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "na.html.tmpl", view); err != nil {
		t.Fatalf("execute na.html.tmpl: %v", err)
	}
	plain := squash(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(html.UnescapeString(buf.String()), " "))
	for _, bad := range []string{
		"1 representanter",
		"1 siste rapporter",
		"1 Dokument 3-saker",
		"1 nye oppføringer",
		"1 oppføringer",
		"1 uendrede oppføringer",
		"1 personer i begge utgaver",
		"De 1 nyeste av 1 ikke-enstemmige voteringer",
		"Tabellen viser de 1 nyeste",
		"fordelt på 1 representant",
	} {
		if strings.Contains(plain, bad) {
			t.Errorf("na.html.tmpl with count=1 rendered ungrammatical %q", bad)
		}
	}
	for _, want := range []string{
		"For 1 representant",
		"1 rapport publisert direkte på riksrevisjonen.no",
		"1 Dokument 3-sak",
		"1 ny oppføring",
		"1 oppføring som ikke lenger står",
		"1 uendret oppføring",
		"1 person i begge utgaver",
		"1 ikke-enstemmig votering",
		"1 avvik for 1 representant",
		"Tabellen viser dette avviket;",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("na.html.tmpl with count=1 missing singular phrasing %q", want)
		}
	}
}
