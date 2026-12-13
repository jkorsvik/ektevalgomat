package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

func TestBuildSagtStemtViewCoversAllNinePartiesCalmly(t *testing.T) {
	ds := data.Store
	vm := buildSagtStemtView(ds, SnapshotDate)

	if vm.Meta.Path != "/sagt-og-stemt" {
		t.Errorf("Meta.Path = %q, want /sagt-og-stemt", vm.Meta.Path)
	}
	if vm.Meta.Title == "" || vm.Meta.Description == "" || vm.Meta.Canonical == "" {
		t.Errorf("Meta incomplete: %+v", vm.Meta)
	}
	if vm.PartyCount != len(ds.Parties) || vm.PartyCount != 9 {
		t.Errorf("PartyCount = %d, want 9", vm.PartyCount)
	}
	if vm.StatementCount != len(ds.Statements) || vm.StatementCount == 0 {
		t.Errorf("StatementCount = %d, want %d", vm.StatementCount, len(ds.Statements))
	}
	if vm.TotalRows == 0 || vm.ShownCount != vm.TotalRows || len(vm.Rows) != vm.TotalRows {
		t.Fatalf("TotalRows=%d ShownCount=%d len(Rows)=%d; want non-zero equal counts",
			vm.TotalRows, vm.ShownCount, len(vm.Rows))
	}
	if vm.UlikTotal == 0 {
		t.Errorf("UlikTotal = 0, want at least 1 documented shift/split (e.g. utsagn-12 frp, utsagn-59 sv)")
	}
	if vm.SammeTotal == 0 {
		t.Errorf("SammeTotal = 0, want at least 1 coded alignment")
	}
	if vm.KobletTotal == 0 {
		t.Errorf("KobletTotal = 0, want at least 1 programme-to-action row")
	}
	if vm.UlikTotal+vm.SammeTotal+vm.KobletTotal != vm.TotalRows {
		t.Errorf("status totals %d + %d + %d != TotalRows %d",
			vm.UlikTotal, vm.SammeTotal, vm.KobletTotal, vm.TotalRows)
	}

	// Symmetry check: all 9 parties appear in canonical ds.Parties order with live counts.
	if len(vm.PartySummaries) != len(ds.Parties) {
		t.Fatalf("PartySummaries len = %d, want %d", len(vm.PartySummaries), len(ds.Parties))
	}
	sumTotal, sumUlik, sumSamme, sumKoblet := 0, 0, 0, 0
	for i, ps := range vm.PartySummaries {
		wantParty := ds.Parties[i]
		if ps.ID != wantParty.ID || ps.Short != wantParty.Short || ps.Name != wantParty.Name {
			t.Errorf("PartySummaries[%d] = %+v, want party %+v", i, ps, wantParty)
		}
		if ps.Total == 0 {
			t.Errorf("party %s has 0 comparisons, want > 0 across all 9 parties", ps.ID)
		}
		if ps.Ulik+ps.Samme+ps.Koblet != ps.Total {
			t.Errorf("party %s breakdown %d+%d+%d != Total %d", ps.ID, ps.Ulik, ps.Samme, ps.Koblet, ps.Total)
		}
		sumTotal += ps.Total
		sumUlik += ps.Ulik
		sumSamme += ps.Samme
		sumKoblet += ps.Koblet
	}
	if sumTotal != vm.TotalRows || sumUlik != vm.UlikTotal || sumSamme != vm.SammeTotal || sumKoblet != vm.KobletTotal {
		t.Errorf("party summary sums (%d/%d/%d/%d) != totals (%d/%d/%d/%d)",
			sumTotal, sumUlik, sumSamme, sumKoblet, vm.TotalRows, vm.UlikTotal, vm.SammeTotal, vm.KobletTotal)
	}

	banned := regexp.MustCompile(`(?i)løgner|løftebrudd|hykler`)
	seenPair := map[string]bool{}
	for _, row := range vm.Rows {
		key := fmt.Sprintf("%s:%s", row.StatementID, row.PartyID)
		if seenPair[key] {
			t.Errorf("duplicate comparison row for %s", key)
		}
		seenPair[key] = true

		if row.StatementNumber <= 0 || strings.TrimSpace(row.StatementShort) == "" {
			t.Errorf("%s: missing statement metadata", key)
		}
		wantHref := fmt.Sprintf("/utsagn/%d#party-%s", row.StatementNumber, row.PartyID)
		if row.StatementHref != wantHref {
			t.Errorf("%s: StatementHref = %q, want %q", key, row.StatementHref, wantHref)
		}
		if strings.TrimSpace(row.WordQuote) == "" || strings.TrimSpace(row.WordSourceName) == "" || strings.TrimSpace(row.WordSourceKind) == "" {
			t.Errorf("%s: incomplete Word column: quote=%q source=%q kind=%q",
				key, row.WordQuote, row.WordSourceName, row.WordSourceKind)
		}
		if strings.TrimSpace(row.ActionSummary) == "" || strings.TrimSpace(row.ActionPositionWord) == "" ||
			strings.TrimSpace(row.ActionPositionLabel) == "" || strings.TrimSpace(row.ActionSourceName) == "" ||
			strings.TrimSpace(row.ActionDate) == "" {
			t.Errorf("%s: incomplete Action column: %+v", key, row)
		}
		switch row.Status {
		case sagtStemtStatusUlik, sagtStemtStatusSamme, sagtStemtStatusKoblet:
		default:
			t.Errorf("%s: unexpected status %q", key, row.Status)
		}
		if strings.TrimSpace(row.StatusLabel) == "" || strings.TrimSpace(row.ContextNote) == "" {
			t.Errorf("%s: missing StatusLabel or ContextNote", key)
		}
		for _, field := range []string{row.StatusLabel, row.ContextNote, row.WordSourceKind, row.ActionType, row.ActionSummary} {
			if banned.MatchString(field) {
				t.Errorf("%s: contains banned outrage terminology in %q", key, field)
			}
		}
	}

	// Self-comparison guard: a floor speech (plenumsinnlegg) with no other Tier-A
	// action must never be compared against itself.
	for _, forbidden := range []string{"utsagn-02:rodt", "utsagn-57:sp"} {
		if seenPair[forbidden] {
			t.Errorf("%s should not appear when plenumsinnlegg is the only Tier-A record", forbidden)
		}
	}

	t.Logf("live /sagt-og-stemt counts: total=%d (ulik=%d, samme=%d, koblet=%d), parties=%+v",
		vm.TotalRows, vm.UlikTotal, vm.SammeTotal, vm.KobletTotal, vm.PartySummaries)
}

func TestFilterSagtStemtViewDoesNotMutateBaseAndHandlesEdgeCases(t *testing.T) {
	base := buildSagtStemtView(data.Store, SnapshotDate)
	origLen := len(base.Rows)
	origFirstID := base.Rows[0].StatementID + ":" + base.Rows[0].PartyID

	// Filter by party (with whitespace and mixed case).
	byParty := filterSagtStemtView(base, " AP ", "")
	if !byParty.Filtered || byParty.SelectedParty != "ap" || byParty.SelectedStatus != "" {
		t.Errorf("byParty flags: Filtered=%v SelectedParty=%q SelectedStatus=%q",
			byParty.Filtered, byParty.SelectedParty, byParty.SelectedStatus)
	}
	if byParty.ShownCount == 0 || byParty.ShownCount >= origLen || byParty.TotalRows != origLen {
		t.Errorf("byParty counts: Shown=%d Total=%d orig=%d", byParty.ShownCount, byParty.TotalRows, origLen)
	}
	for _, r := range byParty.Rows {
		if r.PartyID != "ap" {
			t.Errorf("byParty returned non-ap row: %s", r.PartyID)
		}
	}

	// Mutating filtered result must not mutate base.
	byParty.Rows[0].PartyID = "mutated"
	if base.Rows[0].StatementID+":"+base.Rows[0].PartyID != origFirstID {
		t.Errorf("filterSagtStemtView mutated base.Rows[0]")
	}
	if len(base.Rows) != origLen {
		t.Errorf("base.Rows len changed from %d to %d", origLen, len(base.Rows))
	}

	// Filter by status.
	byStatus := filterSagtStemtView(base, "", " ULIK ")
	if !byStatus.Filtered || byStatus.SelectedStatus != "ulik" || byStatus.ShownCount != base.UlikTotal {
		t.Errorf("byStatus: Filtered=%v SelectedStatus=%q Shown=%d want %d",
			byStatus.Filtered, byStatus.SelectedStatus, byStatus.ShownCount, base.UlikTotal)
	}
	for _, r := range byStatus.Rows {
		if r.Status != sagtStemtStatusUlik {
			t.Errorf("byStatus returned status %q, want ulik", r.Status)
		}
	}

	// Combined filter.
	both := filterSagtStemtView(base, "frp", "ulik")
	if !both.Filtered || both.ShownCount == 0 {
		t.Errorf("combined frp+ulik: Filtered=%v Shown=%d, want > 0", both.Filtered, both.ShownCount)
	}
	for _, r := range both.Rows {
		if r.PartyID != "frp" || r.Status != sagtStemtStatusUlik {
			t.Errorf("combined filter leaked row %s/%s", r.PartyID, r.Status)
		}
	}

	// Unknown / invalid query params are ignored cleanly.
	unknown := filterSagtStemtView(base, "ikke-et-parti", "ugyldig-status")
	if unknown.Filtered || unknown.SelectedParty != "" || unknown.SelectedStatus != "" {
		t.Errorf("unknown params should be ignored: Filtered=%v Party=%q Status=%q",
			unknown.Filtered, unknown.SelectedParty, unknown.SelectedStatus)
	}
	if unknown.ShownCount != origLen || len(unknown.Rows) != origLen {
		t.Errorf("unknown params changed row count: got %d, want %d", unknown.ShownCount, origLen)
	}
}

func TestSagtStemtRouteMeetsSiteInvariantsAndFiltersSafely(t *testing.T) {
	srv := newTestServer()

	// Unfiltered page
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/sagt-og-stemt", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt status = %d, want 200", w.Code)
	}
	body := w.Body.String()

	if got := strings.Count(body, "<h1"); got != 1 {
		t.Errorf("/sagt-og-stemt has %d <h1> elements, want 1", got)
	}
	for _, want := range []string{
		`<main id="main-content"`,
		`<a class="skip-link" href="#main-content">`,
		`<footer class="site">`,
		`<h1>Sagt mot stemt</h1>`,
		`Spørsmålet:`,
		`Kilden:`,
		`Det som mangler:`,
		`Relaterte spørsmål:`,
		`href="/utforsk"`,
		`href="/bidra"`,
		`href="/folg-pengene"`,
		`action="/sagt-og-stemt#sammenligninger"`,
		`method="get"`,
		`Hva partiet sa`,
		`Hva partiet stemte i Stortinget`,
		`Kontekst`,
		`class="table-scroll"`,
		`class="data-table ss-summary-table"`,
		`Viser `,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/sagt-og-stemt missing %q", want)
		}
	}

	// All 9 party dots appear symmetrically.
	for _, p := range data.Store.Parties {
		dot := fmt.Sprintf(`rom-dot-%s`, p.ID)
		if !strings.Contains(body, dot) {
			t.Errorf("/sagt-og-stemt missing party dot %s", dot)
		}
	}

	// Zero outrage copy.
	if regexp.MustCompile(`(?i)løgner|løftebrudd`).MatchString(body) {
		t.Error("/sagt-og-stemt must never contain outrage labels like løgner or løftebrudd")
	}

	// Zero inline scripts, inline styles, on*= handlers, or dot-decimals.
	for _, tag := range scriptOpenTagRe.FindAllString(body, -1) {
		if !scriptSrcAttrRe.MatchString(tag) {
			t.Errorf("/sagt-og-stemt must not emit inline <script> tags: %s", tag)
		}
	}
	if regexp.MustCompile(`(?i)<script\b[^>]*>[^<]*[^\s<]`).MatchString(body) {
		t.Error("/sagt-og-stemt must not emit inline <script> content")
	}
	if regexp.MustCompile(`(?i)\bstyle\s*=`).MatchString(body) {
		t.Error("/sagt-og-stemt must not contain inline style= attributes")
	}
	if regexp.MustCompile(`(?i)\bon[a-z]+\s*=`).MatchString(body) {
		t.Error("/sagt-og-stemt must not contain inline on*= event attributes")
	}
	if found := regexp.MustCompile(`>[-−]?[0-9]+\.[0-9]+<`).FindAllString(body, -1); len(found) > 0 {
		t.Errorf("/sagt-og-stemt prints dot-decimal cells: %v", found)
	}

	// Filtered route works and exposes reset link.
	wf := httptest.NewRecorder()
	srv.ServeHTTP(wf, httptest.NewRequest("GET", "/sagt-og-stemt?parti=frp&status=ulik", nil))
	if wf.Code != http.StatusOK {
		t.Fatalf("filtered GET status = %d, want 200", wf.Code)
	}
	fbody := wf.Body.String()
	if !strings.Contains(fbody, "Nullstill filter") {
		t.Error("filtered /sagt-og-stemt missing Nullstill filter link")
	}
	if !strings.Contains(fbody, `href="/utsagn/12#party-frp"`) {
		t.Error("filtered /sagt-og-stemt?parti=frp&status=ulik missing /utsagn/12#party-frp")
	}

	// XSS query params are ignored and never reflected unescaped.
	wx := httptest.NewRecorder()
	srv.ServeHTTP(wx, httptest.NewRequest("GET", `/sagt-og-stemt?parti=%3Cscript%3Ealert(1)%3C/script%3E&status=%22%3E%3Cimg%20src=x%20onerror=1%3E`, nil))
	if wx.Code != http.StatusOK {
		t.Fatalf("XSS GET status = %d, want 200", wx.Code)
	}
	xbody := wx.Body.String()
	if strings.Contains(strings.ToLower(xbody), "<script>") || strings.Contains(xbody, "alert(1)") || strings.Contains(xbody, "onerror=1") {
		t.Error("/sagt-og-stemt reflected XSS payload in HTML")
	}
}

func TestSagtStemtNoDoubleQuotedGuillemets(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/sagt-og-stemt", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	for _, bad := range []string{`«"`, `"»`, `«&#34;`, `&#34;»`, `««`, `»»`} {
		if strings.Contains(body, bad) {
			t.Errorf("/sagt-og-stemt contains double-quoted guillemet sequence %q", bad)
		}
	}
}

func TestSagtStemtSelfComparisonAndDirectionGuards(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	// Case 1: A Tier-A evidence item whose EvidenceType is a word type
	// (e.g. uttalelse or pressemelding) must NEVER be compared against itself.
	dsSelf := &data.Dataset{
		Parties: []data.Party{{ID: "ap", Short: "Ap", Name: "Arbeiderpartiet"}},
		Statements: []data.Statement{{
			ID: "utsagn-99", Number: 99, ShortName: "Test", Text: "Test", Dimension: "Test",
		}},
		Evidence: []data.Evidence{{
			ID:           "ev-self-uttalelse",
			StatementID:  "utsagn-99",
			PartyID:      "ap",
			Date:         "2026-05-01",
			EvidenceType: "uttalelse",
			SourceTier:   "A",
			Position:     intPtr(1),
			ScanSummary:  "Uttalelse i sal.",
			SourceName:   "Stortinget",
		}},
	}
	vmSelf := buildSagtStemtView(dsSelf, SnapshotDate)
	if len(vmSelf.Rows) != 0 {
		t.Errorf("Tier-A word evidence was compared against itself: got %d rows, want 0", len(vmSelf.Rows))
	}

	// Case 2: Word position (0, neutral) and action position (+1) do NOT share
	// sign/direction; when ComputeCell does not mark ulik, row must NOT be
	// classified as "samme" (must fall back to "koblet").
	dsDir := &data.Dataset{
		Parties: []data.Party{{ID: "ap", Short: "Ap", Name: "Arbeiderpartiet"}},
		Statements: []data.Statement{{
			ID: "utsagn-98", Number: 98, ShortName: "Retning", Text: "Retning", Dimension: "Test",
		}},
		Evidence: []data.Evidence{
			{
				ID:              "ev-word-neutral",
				StatementID:     "utsagn-98",
				PartyID:         "ap",
				Date:            "2026-04-01",
				EvidenceType:    "partiprogram",
				SourceTier:      "C",
				Position:        intPtr(0),
				VerbatimExcerpt: `"Vi vil vurdere dette nærmere."`,
				SourceName:      "Partiprogram",
			},
			{
				ID:              "ev-action-pos",
				StatementID:     "utsagn-98",
				PartyID:         "ap",
				Date:            "2026-05-01",
				EvidenceType:    "voteringsspor",
				SourceTier:      "A",
				Position:        intPtr(1),
				ScanSummary:     "Stemte for forslaget.",
				VerbatimExcerpt: `"Stortinget ber regjeringen..."`,
				SourceName:      "Votering",
			},
		},
	}
	vmDir := buildSagtStemtView(dsDir, SnapshotDate)
	if len(vmDir.Rows) != 1 {
		t.Fatalf("expected 1 row for direction guard test, got %d", len(vmDir.Rows))
	}
	if vmDir.Rows[0].Status == sagtStemtStatusSamme {
		t.Errorf("word position 0 and action position +1 must NOT be labeled %q; got %q", sagtStemtStatusSamme, vmDir.Rows[0].Status)
	}
	if vmDir.Rows[0].Status != sagtStemtStatusKoblet && vmDir.Rows[0].Status != sagtStemtStatusUlik {
		t.Errorf("unexpected status %q", vmDir.Rows[0].Status)
	}
	// Also verify quotes were stripped cleanly.
	if strings.HasPrefix(vmDir.Rows[0].WordQuote, `"`) || strings.HasSuffix(vmDir.Rows[0].WordQuote, `"`) {
		t.Errorf("WordQuote still wrapped in straight quotes: %q", vmDir.Rows[0].WordQuote)
	}
	if strings.HasPrefix(vmDir.Rows[0].ActionExcerpt, `"`) || strings.HasSuffix(vmDir.Rows[0].ActionExcerpt, `"`) {
		t.Errorf("ActionExcerpt still wrapped in straight quotes: %q", vmDir.Rows[0].ActionExcerpt)
	}
}

func TestSagtStemtUnfilteredCollapsesKobletAndFilteredExpands(t *testing.T) {
	srv := newTestServer()

	// Unfiltered page: coded cards visible directly, koblet cards collapsed inside <details class="ss-koblet-details">.
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/sagt-og-stemt", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt status = %d", w.Code)
	}
	body := w.Body.String()

	detailsIdx := strings.Index(body, `<details class="ss-koblet-details">`)
	if detailsIdx < 0 {
		t.Fatalf("unfiltered /sagt-og-stemt missing collapsed <details class=\"ss-koblet-details\">")
	}
	if strings.Contains(body, `<details class="ss-koblet-details" open`) {
		t.Error("unfiltered /sagt-og-stemt must collapse .ss-koblet-details by default (no open attribute)")
	}
	beforeDetails := body[:detailsIdx]
	afterDetails := body[detailsIdx:]
	if !strings.Contains(beforeDetails, `ss-card-ulik`) || !strings.Contains(beforeDetails, `ss-card-samme`) {
		t.Error("unfiltered /sagt-og-stemt must display ulik and samme cards directly before .ss-koblet-details")
	}
	if strings.Contains(beforeDetails, `ss-card-koblet`) {
		t.Error("unfiltered /sagt-og-stemt must not display koblet cards outside .ss-koblet-details")
	}
	if !strings.Contains(afterDetails, `ss-card-koblet`) {
		t.Error("unfiltered /sagt-og-stemt must render koblet cards inside .ss-koblet-details")
	}
	if !strings.Contains(afterDetails, `programpunkter koblet til vedtak`) {
		t.Error("unfiltered /sagt-og-stemt .ss-koblet-details summary missing clear Norwegian label")
	}

	// Filtered by status=koblet: expanded directly, no .ss-koblet-details wrapper.
	wk := httptest.NewRecorder()
	srv.ServeHTTP(wk, httptest.NewRequest("GET", "/sagt-og-stemt?status=koblet", nil))
	if wk.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt?status=koblet status = %d", wk.Code)
	}
	kbody := wk.Body.String()
	if strings.Contains(kbody, `ss-koblet-details`) {
		t.Error("filtered /sagt-og-stemt?status=koblet must show koblet rows expanded directly without .ss-koblet-details")
	}
	if !strings.Contains(kbody, `ss-card-koblet`) {
		t.Error("filtered /sagt-og-stemt?status=koblet rendered no koblet cards")
	}

	// Filtered by parti=ap: expanded directly, no .ss-koblet-details wrapper.
	wp := httptest.NewRecorder()
	srv.ServeHTTP(wp, httptest.NewRequest("GET", "/sagt-og-stemt?parti=ap", nil))
	if wp.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt?parti=ap status = %d", wp.Code)
	}
	pbody := wp.Body.String()
	if strings.Contains(pbody, `ss-koblet-details`) {
		t.Error("filtered /sagt-og-stemt?parti=ap must show matching rows expanded directly without .ss-koblet-details")
	}
}

func TestScoringComputeCellUnaffectedByProgramWordPositions(t *testing.T) {
	orig := data.Store

	// Build a shallow copy of Dataset with aggressively mutated ProgramPoint.WordPositions
	// across every programme point and every statement.
	mutated := *orig
	mutated.Programs = make([]data.Program, len(orig.Programs))
	for i, prog := range orig.Programs {
		pCopy := prog
		pCopy.Points = make([]data.ProgramPoint, len(prog.Points))
		for j, pt := range prog.Points {
			ptCopy := pt
			wp := make(map[string]int, len(pt.Statements)+1)
			for k, sid := range pt.Statements {
				if k%2 == 0 {
					wp[sid] = -2
				} else {
					wp[sid] = 2
				}
			}
			if len(orig.Statements) > 0 {
				wp[orig.Statements[0].ID] = -1
			}
			ptCopy.WordPositions = wp
			ptCopy.WordPositionNote = "Mutert testnotat"
			pCopy.Points[j] = ptCopy
		}
		mutated.Programs[i] = pCopy
	}

	checked := 0
	for _, stmt := range orig.Statements {
		for _, party := range orig.Parties {
			want := scoring.ComputeCell(orig, stmt.ID, party.ID)
			got := scoring.ComputeCell(&mutated, stmt.ID, party.ID)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("scoring.ComputeCell(%s, %s) changed after mutating ProgramPoint.WordPositions:\ngot:  %+v\nwant: %+v",
					stmt.ID, party.ID, got, want)
			}
			checked++
		}
	}
	if checked != len(orig.Statements)*len(orig.Parties) || checked < 500 {
		t.Fatalf("checked %d cells, want all %d*%d cells", checked, len(orig.Statements), len(orig.Parties))
	}
}

func TestSagtStemtProgramWordPositionsClassification(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	banned := regexp.MustCompile(`(?i)løftebrudd|hykler|løgn`)

	ds := &data.Dataset{
		Parties: []data.Party{{ID: "ap", Short: "Ap", Name: "Arbeiderpartiet"}},
		Statements: []data.Statement{
			{ID: "utsagn-101", Number: 101, ShortName: "Motsatt", Text: "Motsatt", Dimension: "Test"},
			{ID: "utsagn-102", Number: 102, ShortName: "Samme", Text: "Samme", Dimension: "Test"},
			{ID: "utsagn-103", Number: 103, ShortName: "Nøytral", Text: "Nøytral", Dimension: "Test"},
			{ID: "utsagn-104", Number: 104, ShortName: "Ukodet", Text: "Ukodet", Dimension: "Test"},
			{ID: "utsagn-105", Number: 105, ShortName: "Prioritet", Text: "Prioritet", Dimension: "Test"},
			{ID: "utsagn-106", Number: 106, ShortName: "Motsatt negativ", Text: "Motsatt negativ", Dimension: "Test"},
		},
		Programs: []data.Program{{
			ID:         "ap",
			SourceName: "Testprogram 2025–2029",
			SourceURL:  "https://example.org/program",
			Points: []data.ProgramPoint{
				{
					Dimension:        "Test",
					Topic:            "Motsatt retning",
					Quote:            "Vi vil innføre tiltaket nå.",
					Where:            "s. 10",
					Statements:       []string{"utsagn-101"},
					WordPositions:    map[string]int{"utsagn-101": 2},
					WordPositionNote: "Programmet går tydelig inn for tiltaket.",
				},
				{
					Dimension:        "Test",
					Topic:            "Samme retning",
					Quote:            "Vi støtter ordningen fullt ut.",
					Where:            "s. 11",
					Statements:       []string{"utsagn-102"},
					WordPositions:    map[string]int{"utsagn-102": 2},
					WordPositionNote: "Programmet støtter ordningen direkte.",
				},
				{
					Dimension:        "Test",
					Topic:            "Nøytralt programpunkt",
					Quote:            "Vi vil vurdere ulike modeller nærmere.",
					Where:            "s. 12",
					Statements:       []string{"utsagn-103"},
					WordPositions:    map[string]int{"utsagn-103": 0},
					WordPositionNote: "Programmet er åpent for flere modeller.",
				},
				{
					Dimension:  "Test",
					Topic:      "Ukodet programpunkt",
					Quote:      "Generelt utsagn uten tydelig retning.",
					Where:      "s. 13",
					Statements: []string{"utsagn-104"},
				},
				// Uncoded entry BEFORE coded entry for utsagn-105: coded must win deterministically.
				{
					Dimension:  "Test",
					Topic:      "Ukodet først",
					Quote:      "Generell formulering uten koding.",
					Where:      "s. 14",
					Statements: []string{"utsagn-105"},
				},
				{
					Dimension:        "Test",
					Topic:            "Kodet deretter",
					Quote:            "Presist løfte i programmet.",
					Where:            "s. 15",
					Statements:       []string{"utsagn-105"},
					WordPositions:    map[string]int{"utsagn-105": -2},
					WordPositionNote: "Presist kodet mot forslaget.",
				},
				{
					Dimension:        "Test",
					Topic:            "Motsatt negativ mot positiv",
					Quote:            "Vi går imot dette grepet.",
					Where:            "s. 16",
					Statements:       []string{"utsagn-106"},
					WordPositions:    map[string]int{"utsagn-106": -1},
					WordPositionNote: "Programmet går imot grepet.",
				},
			},
		}},
		Evidence: []data.Evidence{
			{
				ID: "ev-a-101", StatementID: "utsagn-101", PartyID: "ap", Date: "2026-05-01",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(-1),
				ScanSummary: "Stemte mot tiltaket.", SourceName: "Stortinget",
			},
			{
				ID: "ev-a-102", StatementID: "utsagn-102", PartyID: "ap", Date: "2026-05-01",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(1),
				ScanSummary: "Stemte for ordningen.", SourceName: "Stortinget",
			},
			{
				ID: "ev-a-103", StatementID: "utsagn-103", PartyID: "ap", Date: "2026-05-01",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(1),
				ScanSummary: "Stemte for modellen.", SourceName: "Stortinget",
			},
			{
				ID: "ev-a-104", StatementID: "utsagn-104", PartyID: "ap", Date: "2026-05-01",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(1),
				ScanSummary: "Stemte for forslaget.", SourceName: "Stortinget",
			},
			{
				ID: "ev-a-105", StatementID: "utsagn-105", PartyID: "ap", Date: "2026-05-01",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(-1),
				ScanSummary: "Stemte mot forslaget.", SourceName: "Stortinget",
			},
			{
				ID: "ev-a-106", StatementID: "utsagn-106", PartyID: "ap", Date: "2026-05-01",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(1),
				ScanSummary: "Stemte for grepet.", SourceName: "Stortinget",
			},
		},
	}

	vm := buildSagtStemtView(ds, SnapshotDate)
	byStmt := map[string]sagtStemtRow{}
	for _, r := range vm.Rows {
		byStmt[r.StatementID] = r
	}

	// 1. Opposite direction (+2 vs -1) -> ulik with calm WordPositionNote
	r101 := byStmt["utsagn-101"]
	if r101.Status != sagtStemtStatusUlik || !r101.HasCodedWord {
		t.Errorf("utsagn-101: Status=%q HasCodedWord=%v, want ulik / true", r101.Status, r101.HasCodedWord)
	}
	if !strings.Contains(r101.ContextNote, "Programmet går tydelig inn for tiltaket.") {
		t.Errorf("utsagn-101: ContextNote missing WordPositionNote: %q", r101.ContextNote)
	}
	if banned.MatchString(r101.ContextNote) || banned.MatchString(r101.StatusLabel) {
		t.Errorf("utsagn-101: accusatory jargon found in %q / %q", r101.StatusLabel, r101.ContextNote)
	}

	// 2. Same direction (+2 vs +1) -> samme
	r102 := byStmt["utsagn-102"]
	if r102.Status != sagtStemtStatusSamme || !r102.HasCodedWord {
		t.Errorf("utsagn-102: Status=%q HasCodedWord=%v, want samme / true", r102.Status, r102.HasCodedWord)
	}

	// 3. Neutral 0 vs +1 -> koblet (never ulik or samme; an open/neutral quote is not an opposite direction)
	r103 := byStmt["utsagn-103"]
	if r103.Status != sagtStemtStatusKoblet || !r103.HasCodedWord {
		t.Errorf("utsagn-103: Status=%q HasCodedWord=%v, want koblet / true for neutral 0 vs +1", r103.Status, r103.HasCodedWord)
	}

	// 4. Uncoded -> koblet
	r104 := byStmt["utsagn-104"]
	if r104.Status != sagtStemtStatusKoblet || r104.HasCodedWord {
		t.Errorf("utsagn-104: Status=%q HasCodedWord=%v, want koblet / false", r104.Status, r104.HasCodedWord)
	}

	// 5. Coded progEntry preferred over earlier uncoded progEntry
	r105 := byStmt["utsagn-105"]
	if r105.Status != sagtStemtStatusSamme || !r105.HasCodedWord || r105.WordTopic != "Kodet deretter" {
		t.Errorf("utsagn-105: Status=%q HasCodedWord=%v WordTopic=%q, want samme / true / Kodet deretter",
			r105.Status, r105.HasCodedWord, r105.WordTopic)
	}

	// 6. Opposite direction (-1 vs +1) -> ulik
	r106 := byStmt["utsagn-106"]
	if r106.Status != sagtStemtStatusUlik || !r106.HasCodedWord {
		t.Errorf("utsagn-106: Status=%q HasCodedWord=%v, want ulik / true", r106.Status, r106.HasCodedWord)
	}
}

func TestSagtStemtSymmetricalCodedCoverageAcrossAllNineParties(t *testing.T) {
	vm := buildSagtStemtView(data.Store, SnapshotDate)

	if len(vm.PartySummaries) != 9 {
		t.Fatalf("PartySummaries len = %d, want 9", len(vm.PartySummaries))
	}
	codedTotal := vm.UlikTotal + vm.SammeTotal
	t.Logf("Sagt-og-stemt totals: ulik=%d samme=%d coded=%d koblet=%d total=%d",
		vm.UlikTotal, vm.SammeTotal, codedTotal, vm.KobletTotal, len(vm.Rows))
	if codedTotal < 30 {
		t.Errorf("total coded comparisons = %d (ulik=%d, samme=%d), want >= 30",
			codedTotal, vm.UlikTotal, vm.SammeTotal)
	}
	for _, ps := range vm.PartySummaries {
		partyCoded := ps.Ulik + ps.Samme
		t.Logf("  %-4s (%-22s): ulik=%d samme=%d coded=%d koblet=%d total=%d",
			ps.ID, ps.Name, ps.Ulik, ps.Samme, partyCoded, ps.Koblet, ps.Total)
		if partyCoded < 2 {
			t.Errorf("party %s (%s) has only %d coded comparisons (ulik=%d, samme=%d, koblet=%d), want >= 2",
				ps.ID, ps.Name, partyCoded, ps.Ulik, ps.Samme, ps.Koblet)
		}
	}

	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/sagt-og-stemt", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	if m := regexp.MustCompile(`\bev-\d{4}-`).FindString(body); m != "" {
		t.Errorf("/sagt-og-stemt leaked raw evidence ID prefix %q", m)
	}
	for _, bad := range []string{`«"`, `"»`, `«&#34;`, `&#34;»`, `««`, `»»`} {
		if strings.Contains(body, bad) {
			t.Errorf("/sagt-og-stemt contains double-quoted guillemet sequence %q", bad)
		}
	}
	if m := regexp.MustCompile(`(?i)løftebrudd|hykler|løgn`).FindString(body); m != "" {
		t.Errorf("/sagt-og-stemt contains accusatory jargon %q", m)
	}
}

func TestSagtStemtIncludesArchivedPlenumsinnleggAndPressemelding(t *testing.T) {
	vm := buildSagtStemtView(data.Store, SnapshotDate)

	plenumParties := map[string]bool{}
	pressParties := map[string]bool{}
	for _, r := range vm.Rows {
		switch r.WordSourceKind {
		case "Plenumsinnlegg i Stortinget":
			if !r.WordIsVerbatim || strings.TrimSpace(r.WordQuote) == "" || strings.TrimSpace(r.WordSourceURL) == "" {
				t.Errorf("%s/%s: Plenumsinnlegg row must have verbatim quote and source URL", r.StatementID, r.PartyID)
			}
			plenumParties[r.PartyID] = true
		case "Pressemelding":
			if !r.WordIsVerbatim || strings.TrimSpace(r.WordQuote) == "" || strings.TrimSpace(r.WordSourceURL) == "" {
				t.Errorf("%s/%s: Pressemelding row must have verbatim quote and source URL", r.StatementID, r.PartyID)
			}
			pressParties[r.PartyID] = true
		}
	}

	if len(plenumParties) < 6 {
		t.Errorf("/sagt-og-stemt has Plenumsinnlegg i Stortinget for %d parties (%v), want >= 6 across the spectrum", len(plenumParties), plenumParties)
	}
	if len(pressParties) < 2 {
		t.Errorf("/sagt-og-stemt has Pressemelding for %d parties (%v), want >= 2 across blocs", len(pressParties), pressParties)
	}

	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/sagt-og-stemt", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{"Plenumsinnlegg i Stortinget", "Pressemelding"} {
		if !strings.Contains(body, want) {
			t.Errorf("/sagt-og-stemt HTML missing live word source label %q", want)
		}
	}
}

func TestSagtStemtCoversDecember2026FinansdebattenAndPressSymmetrically(t *testing.T) {
	if SnapshotDate < "2026-12-12" {
		t.Errorf("SnapshotDate = %q, want >= 2026-12-12", SnapshotDate)
	}

	// 1. All 9 canonical parties must have an archived December 2026 plenumsinnlegg
	// with a coded position, verbatim excerpt, source URL, and source window,
	// with >= 7 directly from the 2026-12-07 Finansdebatten (refs-202627-12-07).
	decPlenumByParty := map[string]data.Evidence{}
	finansdebattenParties := map[string]bool{}
	for _, e := range data.Store.Evidence {
		if e.EvidenceType != "plenumsinnlegg" || !strings.HasPrefix(e.Date, "2026-12-") {
			continue
		}
		if e.PartyID == "" || e.Position == nil {
			continue
		}
		if strings.TrimSpace(e.VerbatimExcerpt) == "" || strings.TrimSpace(e.SourceURL) == "" {
			t.Errorf("%s (%s): Dec 2026 plenumsinnlegg missing verbatim excerpt or source_url", e.ID, e.PartyID)
			continue
		}
		w, hasWin := data.SourceWindowFor(e.ID)
		if !hasWin || w.WindowChars == 0 {
			t.Errorf("%s (%s): Dec 2026 plenumsinnlegg missing archived source window", e.ID, e.PartyID)
			continue
		}
		decPlenumByParty[e.PartyID] = e
		if e.Date == "2026-12-07" && strings.Contains(e.SourceURL, "refs-202627-12-07") {
			finansdebattenParties[e.PartyID] = true
		}
	}
	for _, p := range data.Store.Parties {
		if _, ok := decPlenumByParty[p.ID]; !ok {
			t.Errorf("party %s (%s) missing archived December 2026 plenumsinnlegg", p.ID, p.Short)
		}
	}
	if len(finansdebattenParties) < 7 {
		t.Errorf("only %d/9 parties have 2026-12-07 Finansdebatten (refs-202627-12-07) plenumsinnlegg (%v), want >= 7",
			len(finansdebattenParties), finansdebattenParties)
	}

	// 2. /sagt-og-stemt must surface fresh Dec 2026 floor/press evidence across
	// parties and fresh Nov/Dec 2026 Pressemelding rows across left, center, and right,
	// with zero self-comparison bugs.
	vm := buildSagtStemtView(data.Store, SnapshotDate)
	decSagtStemtParties := map[string]bool{}
	novDecPressParties := map[string]bool{}
	for _, r := range vm.Rows {
		isFloorOrPress := r.WordSourceKind == "Plenumsinnlegg i Stortinget" || r.WordSourceKind == "Pressemelding"
		if !isFloorOrPress {
			continue
		}
		// Self-comparison guard on live rows.
		if isWordEvidence(data.Evidence{EvidenceType: r.ActionType, SourceTier: "A"}) ||
			r.ActionType == r.WordSourceKind || r.ActionType == "Stortingshandling" {
			t.Errorf("%s/%s: ActionType %q must never be a word evidence type", r.StatementID, r.PartyID, r.ActionType)
		}
		if r.WordSourceName == r.ActionSourceName {
			t.Errorf("%s/%s: self-comparison against identical source %q", r.StatementID, r.PartyID, r.WordSourceName)
		}
		if !r.WordIsVerbatim || strings.TrimSpace(r.WordQuote) == "" || strings.TrimSpace(r.WordSourceURL) == "" {
			t.Errorf("%s/%s: floor/press row missing verbatim quote or source URL", r.StatementID, r.PartyID)
		}
		if strings.HasSuffix(r.WordWhere, ".12.2026") {
			decSagtStemtParties[r.PartyID] = true
		}
		if r.WordSourceKind == "Pressemelding" && (strings.HasSuffix(r.WordWhere, ".11.2026") || strings.HasSuffix(r.WordWhere, ".12.2026")) {
			novDecPressParties[r.PartyID] = true
		}
	}
	if len(decSagtStemtParties) < 8 {
		t.Errorf("/sagt-og-stemt shows Dec 2026 floor/press rows for %d parties (%v), want >= 8",
			len(decSagtStemtParties), decSagtStemtParties)
	}
	leftPress := novDecPressParties["ap"] || novDecPressParties["sv"] || novDecPressParties["rodt"] || novDecPressParties["mdg"]
	centerPress := novDecPressParties["sp"] || novDecPressParties["v"] || novDecPressParties["krf"]
	rightPress := novDecPressParties["h"] || novDecPressParties["frp"]
	if len(novDecPressParties) < 5 || !leftPress || !centerPress || !rightPress {
		t.Errorf("/sagt-og-stemt Nov/Dec 2026 Pressemelding parties = %v (left=%v center=%v right=%v), want >= 5 spanning all blocs",
			novDecPressParties, leftPress, centerPress, rightPress)
	}

	// 3. Rendered /sagt-og-stemt and statement detail pages render Dec 2026 entries cleanly
	// without raw evidence ID leaks in visible text or double-quoted guillemets.
	srv := newTestServer()
	ssBody := bodyOf(t, srv, "/sagt-og-stemt")
	if m := regexp.MustCompile(`\bev-\d{4}-`).FindString(ssBody); m != "" {
		t.Errorf("/sagt-og-stemt leaked raw evidence ID prefix %q", m)
	}
	if !strings.Contains(ssBody, "07.12.2026") {
		t.Error("/sagt-og-stemt HTML missing formatted 07.12.2026 Finansdebatten date")
	}
	for _, bad := range []string{`«"`, `"»`, `«&#34;`, `&#34;»`, `««`, `»»`} {
		if strings.Contains(ssBody, bad) {
			t.Errorf("/sagt-og-stemt contains double-quoted guillemet sequence %q", bad)
		}
	}
	for _, stmtPath := range []string{"/utsagn/53", "/utsagn/55"} {
		stmtBody := bodyOf(t, srv, stmtPath)
		// Strip prefilled GitHub issueURL hrefs before checking for raw ID leaks in visible prose.
		stripped := regexp.MustCompile(`href='https://github\.com[^']*'`).ReplaceAllString(stmtBody, "")
		if m := regexp.MustCompile(`\bev-\d{4}-`).FindString(stripped); m != "" {
			t.Errorf("%s leaked raw evidence ID prefix %q outside issue report URL", stmtPath, m)
		}
		for _, bad := range []string{`«"`, `"»`, `«&#34;`, `&#34;»`, `««`, `»»`} {
			if strings.Contains(stmtBody, bad) {
				t.Errorf("%s contains double-quoted guillemet sequence %q", stmtPath, bad)
			}
		}
		if !strings.Contains(stmtBody, "Stortingsreferat 07.12.2026") {
			t.Errorf("%s missing Stortingsreferat 07.12.2026", stmtPath)
		}
		if !strings.Contains(stmtBody, `class="source-window-text"`) {
			t.Errorf("%s missing archived source-window-text block", stmtPath)
		}
	}
}

func TestSagtStemtAndGapClosurePR38(t *testing.T) {
	vm := buildSagtStemtView(data.Store, SnapshotDate)
	if vm.TotalRows != 118 || vm.UlikTotal != 12 || vm.SammeTotal != 69 || vm.KobletTotal != 37 {
		t.Errorf("/sagt-og-stemt counts = (total=%d ulik=%d samme=%d koblet=%d), want (118, 12, 69, 37)",
			vm.TotalRows, vm.UlikTotal, vm.SammeTotal, vm.KobletTotal)
	}
	for _, ps := range vm.PartySummaries {
		coded := ps.Ulik + ps.Samme
		if ps.Total < 10 {
			t.Errorf("party %s (%s) has %d /sagt-og-stemt rows, want >= 10", ps.ID, ps.Short, ps.Total)
		}
		if coded < 6 {
			t.Errorf("party %s (%s) has %d coded /sagt-og-stemt rows, want >= 6", ps.ID, ps.Short, coded)
		}
	}

	// Verify specific newly coded programme-vs-vote rows across H, FrP, Sp, KrF.
	rowByKey := map[string]sagtStemtRow{}
	for _, r := range vm.Rows {
		rowByKey[r.StatementID+":"+r.PartyID] = r
	}
	for _, tc := range []struct {
		key        string
		wantStatus string
	}{
		{"utsagn-06:krf", sagtStemtStatusSamme},
		{"utsagn-14:h", sagtStemtStatusSamme},
		{"utsagn-15:krf", sagtStemtStatusSamme},
		{"utsagn-16:frp", sagtStemtStatusSamme},
		{"utsagn-17:sp", sagtStemtStatusUlik},
		{"utsagn-38:sp", sagtStemtStatusUlik},
	} {
		row, ok := rowByKey[tc.key]
		if !ok {
			t.Errorf("missing expected /sagt-og-stemt row %s", tc.key)
			continue
		}
		if row.Status != tc.wantStatus {
			t.Errorf("%s status = %q, want %q", tc.key, row.Status, tc.wantStatus)
		}
	}

	// Verify /utsagn/60 and /utsagn/61 render non-empty party positions without leaks,
	// /utsagn/19 shows Sp's intra-year shift explicitly, and /utsagn/23 keeps April 2026
	// positions while noting 2 kilder, styrken bygger på 1 med posisjon.
	srv := newTestServer()
	for _, path := range []string{"/utsagn/11", "/utsagn/19", "/utsagn/23", "/utsagn/60", "/utsagn/61"} {
		body := bodyOf(t, srv, path)
		if !strings.Contains(body, `class="card party-card"`) {
			t.Errorf("%s missing party cards", path)
		}
		stripped := regexp.MustCompile(`href='https://github\.com[^']*'`).ReplaceAllString(body, "")
		if m := regexp.MustCompile(`\bev-\d{4}-`).FindString(stripped); m != "" {
			t.Errorf("%s leaked raw evidence ID prefix %q", path, m)
		}
		if path == "/utsagn/19" {
			marker := `id="party-sp"`
			idx := strings.Index(body, marker)
			if idx < 0 {
				t.Fatalf("/utsagn/19 missing %s", marker)
			}
			card := body[idx:]
			if next := strings.Index(card[len(marker):], `class="card party-card"`); next >= 0 {
				card = card[:len(marker)+next]
			}
			if !strings.Contains(card, "Endret standpunkt (eksplisitt)") {
				t.Errorf("/utsagn/19 #party-sp missing Endret standpunkt (eksplisitt)")
			}
			if strings.Contains(card, "Ikke nok data") {
				t.Errorf("/utsagn/19 #party-sp still shows Ikke nok data alongside ENDRET POSISJON")
			}
		}
		if path == "/utsagn/23" {
			if got := strings.Count(body, "Sterk (2 kilder, styrken bygger på 1 med posisjon)"); got != 9 {
				t.Errorf("/utsagn/23 strength basis count = %d, want 9 (all 9 parties have 1 April coded + 1 Dec uncoded context)", got)
			}
		}
	}

	// utsagn-34/h is linked as koblet context (redusert egenbetaling / gratis
	// kjernetid), NOT numerically coded as supporting full free kindergarten.
	r34h, ok := rowByKey["utsagn-34:h"]
	if !ok {
		t.Fatal("missing expected /sagt-og-stemt row utsagn-34:h")
	}
	if r34h.Status != sagtStemtStatusKoblet || r34h.HasCodedWord {
		t.Errorf("utsagn-34:h Status=%q HasCodedWord=%v, want %q / false",
			r34h.Status, r34h.HasCodedWord, sagtStemtStatusKoblet)
	}
}

func TestSagtStemtDetectsUnflaggedIntraYearReversal(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	ds := &data.Dataset{
		Parties: []data.Party{{ID: "sp", Short: "Sp", Name: "Senterpartiet"}},
		Statements: []data.Statement{{
			ID: "utsagn-97", Number: 97, ShortName: "Skifte", Text: "Skifte", Dimension: "Test",
		}},
		Programs: []data.Program{{
			ID: "sp", SourceName: "Program", SourceURL: "https://example.org",
			Points: []data.ProgramPoint{{
				Dimension: "Test", Topic: "Punkt", Quote: "Vi er klare.", Where: "s. 1",
				Statements: []string{"utsagn-97"},
			}},
		}},
		Evidence: []data.Evidence{
			{
				ID: "ev-a", StatementID: "utsagn-97", PartyID: "sp", Date: "2026-04-28",
				EvidenceType: "innstilling", SourceTier: "A", Position: intPtr(1),
				ScanSummary: "Første votering.", SourceName: "Innst. A",
			},
			{
				ID: "ev-b", StatementID: "utsagn-97", PartyID: "sp", Date: "2026-12-11",
				EvidenceType: "voteringsspor", SourceTier: "A", Position: intPtr(-1),
				ScanSummary: "Andre votering.", SourceName: "Innst. B",
			},
		},
	}
	vm := buildSagtStemtView(ds, SnapshotDate)
	if len(vm.Rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(vm.Rows))
	}
	r := vm.Rows[0]
	if r.Status != sagtStemtStatusUlik {
		t.Errorf("Status = %q, want %q", r.Status, sagtStemtStatusUlik)
	}
	if strings.Contains(r.ContextNote, "Ikke nok data") {
		t.Errorf("ContextNote contradicted intra-year reversal with Ikke nok data: %q", r.ContextNote)
	}
	if !strings.Contains(r.ContextNote, "Endret posisjon i 2026") {
		t.Errorf("ContextNote missing Endret posisjon i 2026: %q", r.ContextNote)
	}
}
