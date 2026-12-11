package server

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func TestPR22FolgPengeneBudgetSignAndBreakdown(t *testing.T) {
	srv := newTestServer()
	body := html.UnescapeString(bodyOf(t, srv, "/folg-pengene"))

	if strings.Contains(body, "samlet utgiftsramme") {
		t.Error("/folg-pengene must NEVER call the net budget balance a \"samlet utgiftsramme\"")
	}
	if strings.Contains(body, "Innst. 2 S (2026–2027) (2026-2027)") {
		t.Error("/folg-pengene prints duplicate session year in Innst. 2 S kicker")
	}
	if strings.Contains(body, "Kvitteringer fra offentlige kilder · per 2026-10-12") {
		t.Error("/folg-pengene still prints ambiguous single-date badge above December 2026 budget")
	}

	for _, want := range []string{
		"Utsagn per " + SnapshotDate + " · Rammevedtak 2026-12-07",
		"2 550 mrd. kr",
		"netto rammesum",
		"Slik leser du fortegnet",
		"Skatter og avgifter",
		"Utgifter (omr. 1–20):",
		"Skatter/inntekter (omr. 21–22):",
		"Netto sum:",
		// MDG: +52,1 spending, −215,3 taxes/revenues, −163,2 net change, −169,9 net sum
		"+52,1 mrd. kr",
		"−215,3 mrd. kr",
		"−163,2 mrd. kr",
		"−169,9 mrd. kr",
		// FrP: −48,3 spending, +45,9 taxes/revenues
		"−48,3 mrd. kr",
		"+45,9 mrd. kr",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/folg-pengene missing %q", want)
		}
	}
}

func TestPR22BudsjettSignExplanationContractTableScrollAndProposalTypos(t *testing.T) {
	srv := newTestServer()
	body := bodyOf(t, srv, "/budsjett")

	if strings.Contains(body, "Budsjettall er partienes egne forslag, ikke vedtatte bevilgninger.") {
		t.Error("/budsjett still contains stale contradiction in explore-contract gap")
	}
	if strings.Contains(body, "mrd. kroner mill. kroner") {
		t.Error("/budsjett still renders Forslag nr. 82 duplicate unit typo \"mrd. kroner mill. kroner\"")
	}
	if strings.Contains(body, "utslippskutt.»") {
		t.Error("/budsjett still renders Forslag nr. 83 unmatched closing guillemet \"utslippskutt.»\"")
	}

	for _, want := range []string{
		"Rammevedtaket for 2027 ble vedtatt 7. desember 2026 (52–49), mens fagkomiteenes innstillinger (Innst. 3 S–16 S) og endelig saldering gjenstår; partienes detaljerte postforslag under gjelder 2025–2026.",
		"Slik leser du fortegnet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/budsjett missing %q", want)
		}
	}

	// Fortegnsforklaring must appear before Tabell 3.2.
	signIdx := strings.Index(body, "Slik leser du fortegnet")
	tblIdx := strings.Index(body, `<table class="budget-table party-budget">`)
	if signIdx < 0 || tblIdx < 0 || signIdx > tblIdx {
		t.Errorf("/budsjett fortegnsforklaring (idx=%d) must appear right above Tabell 3.2 (idx=%d)", signIdx, tblIdx)
	}

	// Every <table class="budget-obs"> must be immediately inside <div class="table-scroll">.
	obsTotal := strings.Count(body, `<table class="budget-obs">`)
	if obsTotal == 0 {
		t.Fatal("/budsjett rendered zero budget-obs tables")
	}
	wrappedRe := regexp.MustCompile(`<div class="table-scroll">\s*<table class="budget-obs">`)
	wrappedCount := len(wrappedRe.FindAllStringIndex(body, -1))
	if wrappedCount != obsTotal {
		t.Errorf("/budsjett has %d of %d budget-obs tables wrapped in .table-scroll", wrappedCount, obsTotal)
	}
}

func TestPR22ViewModelBudget2027LabelIncludesNettoBreakdown(t *testing.T) {
	payload := buildQuizPayload(data.Store)
	byID := make(map[string]quizParty, len(payload.Parties))
	for _, p := range payload.Parties {
		byID[p.ID] = p
		if p.Receipts == nil {
			t.Fatalf("party %s has nil receipts", p.ID)
		}
		if !strings.Contains(p.Receipts.Budget2027Label, "netto") {
			t.Errorf("%s Budget2027Label = %q, want explicit \"netto\" framing", p.ID, p.Receipts.Budget2027Label)
		}
	}
	if lbl := byID["mdg"].Receipts.Budget2027Label; !strings.Contains(lbl, "+52,1") || !strings.Contains(lbl, "−215,3") {
		t.Errorf("mdg Budget2027Label = %q, want spending (+52,1) and tax/revenue (−215,3) breakdown", lbl)
	}
	if lbl := byID["frp"].Receipts.Budget2027Label; !strings.Contains(lbl, "−48,3") || !strings.Contains(lbl, "+45,9") {
		t.Errorf("frp Budget2027Label = %q, want spending (−48,3) and tax/revenue (+45,9) breakdown", lbl)
	}
}

func TestPR22PersonerPluralizationAndFreshnessBadge(t *testing.T) {
	srv := newTestServer()
	body := bodyOf(t, srv, "/personer")

	if !strings.Contains(body, "183 komitéplasser") {
		t.Error("/personer missing pluralized \"183 komitéplasser\"")
	}
	if strings.Contains(body, "183 komitéplass ") || strings.Contains(body, "183 komitéplass.") || strings.Contains(body, "183 komitéplass<") {
		t.Error("/personer still renders singular \"183 komitéplass\"")
	}
	if !strings.Contains(body, `<span class="snapshot-badge">Utsagn per `+SnapshotDate+`</span>`) {
		t.Errorf("/personer missing clarified badge Utsagn per %s", SnapshotDate)
	}
	if strings.Contains(body, "Øyeblikksbilde: hendelser til og med") {
		t.Error("/personer still renders ambiguous Øyeblikksbilde top badge beside Vervregisteret date")
	}
}

func TestPR22MetodeLocalizedPacketsAndSeparatedSourceLinks(t *testing.T) {
	srv := newTestServer()
	body := bodyOf(t, srv, "/metode")

	review := data.CodingReviewData()
	if got := strings.Count(body, "Begrunnelse og kilder for Stikkprøve "); got != len(review.Packets) {
		t.Errorf("/metode has %d localized Stikkprøve summaries, want %d", got, len(review.Packets))
	}
	if m := regexp.MustCompile(`packet-\d+`).FindString(body); m != "" {
		t.Errorf("/metode still leaks raw packet ID %q", m)
	}
	if !strings.Contains(body, `>åpne</a> · <a `) {
		t.Error("/metode missing \" · \" separator between multiple source links (åpne · åpne)")
	}
	if regexp.MustCompile(`>åpne</a>\s*<a `).MatchString(body) {
		t.Error("/metode still renders adjacent åpne source links without a separator")
	}
}

func TestPR22RobotsTxtAndBrandedHTML404(t *testing.T) {
	srv := newTestServer()

	// 1. /robots.txt
	rw := httptest.NewRecorder()
	srv.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if rw.Code != http.StatusOK {
		t.Fatalf("GET /robots.txt status = %d, want 200", rw.Code)
	}
	if ct := rw.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("GET /robots.txt Content-Type = %q, want text/plain; charset=utf-8", ct)
	}
	robotsBody := rw.Body.String()
	for _, want := range []string{
		"User-agent: *",
		"Allow: /",
		"Sitemap: https://ektevalgomat.no/sitemap.xml",
	} {
		if !strings.Contains(robotsBody, want) {
			t.Errorf("/robots.txt missing %q", want)
		}
	}

	// 2. Branded Norwegian HTML 404 on unmatched routes, unknown party, unknown statement
	for _, path := range []string{"/finnes-ikke", "/gammel/vei", "/parti/ukjent", "/utsagn/9999", "/utsagn/abc"} {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html; charset=utf-8", path, ct)
		}
		body := w.Body.String()
		if got := strings.Count(body, "<h1"); got != 1 {
			t.Errorf("GET %s has %d <h1> elements, want 1", path, got)
		}
		for _, want := range []string{
			"<h1>Siden finnes ikke</h1>",
			`<main id="main-content"`,
			`<footer class="site">`,
			`href="/"`,
			`href="/utforsk"`,
			`href="/folg-pengene"`,
			`href="/partier"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s 404 page missing %q", path, want)
			}
		}
		if strings.Contains(strings.ToLower(body), "<script") {
			t.Errorf("GET %s 404 page must not emit <script>", path)
		}
		if regexp.MustCompile(`(?i)\bstyle\s*=`).MatchString(body) {
			t.Errorf("GET %s 404 page must not contain inline style=", path)
		}
		if regexp.MustCompile(`(?i)\bon[a-z]+\s*=`).MatchString(body) {
			t.Errorf("GET %s 404 page must not contain inline on*=", path)
		}
	}

	// 3. /api/* stays non-HTML 404
	aw := httptest.NewRecorder()
	srv.ServeHTTP(aw, httptest.NewRequest(http.MethodGet, "/api/missing", nil))
	if aw.Code != http.StatusNotFound {
		t.Errorf("GET /api/missing status = %d, want 404", aw.Code)
	}
	if ct := aw.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("GET /api/missing Content-Type = %q, want text/plain", ct)
	}
}

func TestPR22HelpersPluralizationProposalsPacketsAndSplit(t *testing.T) {
	if got := pluralNO(1, "komitéplass", "komitéplasser"); got != "1 komitéplass" {
		t.Errorf("pluralNO(1) = %q, want 1 komitéplass", got)
	}
	if got := pluralNO(183, "komitéplass", "komitéplasser"); got != "183 komitéplasser" {
		t.Errorf("pluralNO(183) = %q, want 183 komitéplasser", got)
	}
	if got := pluralNO(0, "komitéplass", "komitéplasser"); got != "0 komitéplasser" {
		t.Errorf("pluralNO(0) = %q, want 0 komitéplasser", got)
	}

	if got := cleanProposalText("bevilgningen på 3 mrd. kroner mill. kroner benyttes"); got != "bevilgningen på 3 mrd. kroner benyttes" {
		t.Errorf("cleanProposalText(82) = %q", got)
	}
	if got := cleanProposalText("utløse flere prosjekter utslippskutt.»"); got != "utløse flere prosjekter utslippskutt." {
		t.Errorf("cleanProposalText(83) = %q", got)
	}
	if got := cleanProposalText("beholder «ekte sitat»"); got != "beholder «ekte sitat»" {
		t.Errorf("cleanProposalText(balanced) = %q", got)
	}

	if got := packetLabel("packet-01"); got != "Stikkprøve 1" {
		t.Errorf("packetLabel(packet-01) = %q, want Stikkprøve 1", got)
	}
	if got := packetLabel("packet-18"); got != "Stikkprøve 18" {
		t.Errorf("packetLabel(packet-18) = %q, want Stikkprøve 18", got)
	}
	if got := localizePacketRefs("Gjelder packet-03 og packet-15."); got != "Gjelder Stikkprøve 3 og Stikkprøve 15." {
		t.Errorf("localizePacketRefs = %q", got)
	}

	f := data.BudgetFrames2027Data()
	for _, key := range []string{"vedtatt", "frp", "h", "sv", "mdg", "krf", "v"} {
		spend, rev := budget2027AreaSplit(f, key)
		wantTotal := f.Totals.Values[key].ChangeKr
		if spend+rev != wantTotal {
			t.Errorf("budget2027AreaSplit(%s): %d + %d = %d, want %d", key, spend, rev, spend+rev, wantTotal)
		}
	}
}
