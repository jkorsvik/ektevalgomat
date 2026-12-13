package server

import (
	"html"
	"html/template"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
	"github.com/jkorsvik/ektevalgomat/web"
)

func TestBuildFolgPengeneViewCoversAllNinePartiesFunding(t *testing.T) {
	vm := buildFolgPengeneView(data.Store, SnapshotDate)

	if vm.Meta.Path != "/folg-pengene" {
		t.Errorf("Meta.Path = %q, want /folg-pengene", vm.Meta.Path)
	}
	years := data.FinanceYears()
	if len(years) == 0 {
		t.Fatal("data.FinanceYears() returned no years")
	}
	wantLatest := years[len(years)-1]
	if vm.FinanceYear != wantLatest {
		t.Errorf("FinanceYear = %q, want %q", vm.FinanceYear, wantLatest)
	}
	if len(vm.FinanceParties) != len(data.Store.Parties) {
		t.Fatalf("FinanceParties len = %d, want %d (all 9 parties)", len(vm.FinanceParties), len(data.Store.Parties))
	}
	seen := map[string]bool{}
	for _, fp := range vm.FinanceParties {
		seen[fp.ID] = true
		if fp.Income == "" || fp.StateShare == "" || fp.ContribShare == "" {
			t.Errorf("party %s missing funding figures: %+v", fp.ID, fp)
		}
		if strings.Contains(fp.Income, ".") || strings.Contains(fp.StateShare, ".") || strings.Contains(fp.ContribShare, ".") {
			t.Errorf("party %s contains dot decimal instead of Norwegian comma: %+v", fp.ID, fp)
		}
	}
	for _, p := range data.Store.Parties {
		if !seen[p.ID] {
			t.Errorf("party %s missing from FinanceParties", p.ID)
		}
	}
}

func TestBuildFolgPengeneViewDerivesUtsagn01CrossBlockSplit(t *testing.T) {
	vm := buildFolgPengeneView(data.Store, SnapshotDate)

	if vm.LobbyStatementNumber != 1 {
		t.Errorf("LobbyStatementNumber = %d, want 1", vm.LobbyStatementNumber)
	}
	wantFor := map[string]bool{}
	wantMot := map[string]bool{}
	for _, p := range data.Store.Parties {
		cell := scoring.ComputeCell(data.Store, "utsagn-01", p.ID)
		if cell.PartyPosition == nil {
			continue
		}
		if *cell.PartyPosition > 0 {
			wantFor[p.ID] = true
		} else if *cell.PartyPosition < 0 {
			wantMot[p.ID] = true
		}
	}

	gotFor := map[string]bool{}
	for _, c := range vm.LobbyFor {
		gotFor[c.ID] = true
	}
	gotMot := map[string]bool{}
	for _, c := range vm.LobbyMot {
		gotMot[c.ID] = true
	}

	if len(gotFor) != len(wantFor) {
		t.Errorf("LobbyFor has %d parties (%v), want %d (%v)", len(gotFor), vm.LobbyFor, len(wantFor), wantFor)
	}
	if len(gotMot) != len(wantMot) {
		t.Errorf("LobbyMot has %d parties (%v), want %d (%v)", len(gotMot), vm.LobbyMot, len(wantMot), wantMot)
	}
	// Cross-block proof: Venstre and Rødt both in For; Ap and Høyre both in Mot.
	for _, id := range []string{"v", "rodt", "sv", "mdg"} {
		if !gotFor[id] {
			t.Errorf("LobbyFor missing %s (got %v)", id, vm.LobbyFor)
		}
	}
	for _, id := range []string{"ap", "h", "sp", "frp", "krf"} {
		if !gotMot[id] {
			t.Errorf("LobbyMot missing %s (got %v)", id, vm.LobbyMot)
		}
	}

	// Receipt table must have 5 rows with exactly 1 blind-spot row pointing to /utsagn/1.
	if len(vm.ReceiptRows) != 5 {
		t.Fatalf("ReceiptRows len = %d, want 5", len(vm.ReceiptRows))
	}
	blindSpots := 0
	for _, r := range vm.ReceiptRows {
		if r.BlindSpot {
			blindSpots++
			if r.Href != "/utsagn/1" {
				t.Errorf("blind-spot receipt row Href = %q, want /utsagn/1", r.Href)
			}
		}
	}
	if blindSpots != 1 {
		t.Errorf("ReceiptRows has %d blind-spot rows, want exactly 1", blindSpots)
	}
}

func TestBuildFolgPengeneViewComputesCrossBlockVoteAgreement(t *testing.T) {
	vm := buildFolgPengeneView(data.Store, SnapshotDate)

	if vm.VoteTotalRaw != len(data.Votes()) || vm.VoteTotalRaw < 10000 {
		t.Errorf("VoteTotalRaw = %d, want %d (>= 10000)", vm.VoteTotalRaw, len(data.Votes()))
	}
	if vm.SeatTotal != data.SeatTotal() || vm.SeatTotal != 169 {
		t.Errorf("SeatTotal = %d, want 169", vm.SeatTotal)
	}
	if len(vm.CrossBlockPairs) < 4 {
		t.Fatalf("CrossBlockPairs len = %d, want at least 4", len(vm.CrossBlockPairs))
	}
	hasApH := false
	for _, pair := range vm.CrossBlockPairs {
		if pair.Compared < 100 {
			t.Errorf("pair %s/%s Compared = %d, want >= 100", pair.AID, pair.BID, pair.Compared)
		}
		if pair.Pct <= 0 || pair.Pct >= 100 {
			t.Errorf("pair %s/%s Pct = %d, want realistic 1..99", pair.AID, pair.BID, pair.Pct)
		}
		if (pair.AID == "ap" && pair.BID == "h") || (pair.AID == "h" && pair.BID == "ap") {
			hasApH = true
		}
	}
	if !hasApH {
		t.Error("CrossBlockPairs missing Ap/Høyre pair")
	}
}

func TestBuildFolgPengeneViewIncludes2027BudgetAndOwnership(t *testing.T) {
	vm := buildFolgPengeneView(data.Store, SnapshotDate)

	f := data.BudgetFrames2027Data()
	if vm.BudgetYear != 2027 {
		t.Errorf("BudgetYear = %d, want 2027", vm.BudgetYear)
	}
	if vm.BudgetVoteFor != f.Vote.For || vm.BudgetVoteMot != f.Vote.Mot {
		t.Errorf("Budget vote = %d–%d, want %d–%d", vm.BudgetVoteFor, vm.BudgetVoteMot, f.Vote.For, f.Vote.Mot)
	}
	if vm.BudgetVoteFor != 52 || vm.BudgetVoteMot != 49 {
		t.Errorf("Budget vote = %d–%d, want 52–49", vm.BudgetVoteFor, vm.BudgetVoteMot)
	}
	wantVedtattChange := formatMrdRounded(f.Totals.Values["vedtatt"].ChangeKr)
	if vm.BudgetVedtattChange != wantVedtattChange {
		t.Errorf("BudgetVedtattChange = %q, want %q", vm.BudgetVedtattChange, wantVedtattChange)
	}
	if len(vm.BudgetAlternatives) != 6 {
		t.Fatalf("BudgetAlternatives len = %d, want 6", len(vm.BudgetAlternatives))
	}
	wantAlts := map[string]bool{"frp": true, "h": true, "krf": true, "v": true, "sv": true, "mdg": true}
	for _, alt := range vm.BudgetAlternatives {
		if !wantAlts[alt.ID] {
			t.Errorf("unexpected budget alternative party %q", alt.ID)
		}
		delete(wantAlts, alt.ID)
		if alt.Change == "" || strings.Contains(alt.Change, ".") {
			t.Errorf("budget alternative %s Change = %q, want Norwegian comma-formatted mrd", alt.ID, alt.Change)
		}
	}
	if len(wantAlts) != 0 {
		t.Errorf("missing 2027 budget alternatives: %v", wantAlts)
	}

	own := data.SummariseOwnership()
	if vm.OwnershipCompanies != own.Companies || vm.OwnershipCompanies == 0 {
		t.Errorf("OwnershipCompanies = %d, want %d (> 0)", vm.OwnershipCompanies, own.Companies)
	}

	t.Logf("live stats: finance=%s (%s mill. kr total, %s mill. kr state), people=%s, roles=%s, memberships=%s, votes=%s, lobbyFor=%d, lobbyMot=%d, pairs=%v, budget=%d (%s, %d–%d, %d alts), ownership=%d",
		vm.FinanceYear, vm.FinanceTotalMill, vm.FinanceStateMill,
		vm.PeopleCount, vm.RoleCount, vm.CommitteeMemberships, vm.VoteTotal,
		len(vm.LobbyFor), len(vm.LobbyMot), vm.CrossBlockPairs,
		vm.BudgetYear, vm.BudgetVedtattChange, vm.BudgetVoteFor, vm.BudgetVoteMot,
		len(vm.BudgetAlternatives), vm.OwnershipCompanies)
}

func TestFolgPengeneRouteRendersCleanlyAndMeetsSiteInvariants(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/folg-pengene", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /folg-pengene status = %d, want 200", w.Code)
	}
	body := w.Body.String()

	if got := strings.Count(body, "<h1"); got != 1 {
		t.Errorf("/folg-pengene has %d <h1> elements, want 1", got)
	}
	for _, want := range []string{
		`<main id="main-content"`,
		`<a class="skip-link" href="#main-content">`,
		`<footer class="site">`,
		`<h1>Følg pengene</h1>`,
		`Spørsmålet:`,
		`Det som mangler:`,
		`Relaterte spørsmål:`,
		`Ingen offentlig logg i Norge`,
		`href="/penger"`,
		`href="/personer"`,
		`href="/utsagn/1"`,
		`href="/stemmer"`,
		`href="/makt"`,
		`href="/budsjett"`,
		`href="/eierskap"`,
		`href="/utforsk"`,
		`52 for`,
		`49 mot`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/folg-pengene missing %q", want)
		}
	}

	// Zero inline scripts, zero inline style attributes, zero on*= attributes.
	if strings.Contains(strings.ToLower(body), "<script") {
		t.Error("/folg-pengene must not emit any <script> tags")
	}
	if regexp.MustCompile(`(?i)\bstyle\s*=`).MatchString(body) {
		t.Error("/folg-pengene must not contain inline style= attributes")
	}
	if regexp.MustCompile(`(?i)\bon[a-z]+\s*=`).MatchString(body) {
		t.Error("/folg-pengene must not contain inline on*= event attributes")
	}

	// Zero dot-decimals in rendered cells or prose numbers.
	dotCell := regexp.MustCompile(`>[-−]?[0-9]+\.[0-9]+<`)
	if found := dotCell.FindAllString(body, -1); len(found) > 0 {
		t.Errorf("/folg-pengene prints dot-decimal cells: %v", found)
	}

	// Exactly 5 receipt rows in the transparency table.
	receiptRowCount := strings.Count(body, `class="fp-receipt-row`)
	if receiptRowCount != 5 {
		t.Errorf("/folg-pengene has %d receipt rows, want 5", receiptRowCount)
	}
}

func TestFolgPengeneStep2ShowsTopHearingOrgsAndDonorLink(t *testing.T) {
	vm := buildFolgPengeneView(data.Store, SnapshotDate)
	topOrgs := data.TopHearingOrganisations(10)
	if len(topOrgs) != 10 {
		t.Fatalf("data.TopHearingOrganisations(10) len = %d, want 10", len(topOrgs))
	}
	if len(vm.TopHearingOrgs) != 10 {
		t.Fatalf("vm.TopHearingOrgs len = %d, want 10", len(vm.TopHearingOrgs))
	}

	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/folg-pengene", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /folg-pengene status = %d, want 200", w.Code)
	}
	body := squash(w.Body.String())

	if !strings.Contains(body, `href="/penger#givere"`) {
		t.Error(`/folg-pengene missing link href="/penger#givere"`)
	}
	if !strings.Contains(body, "stortingskomiteer") && !strings.Contains(body, "Stortingets åpne høringer") {
		t.Error("/folg-pengene Step 2 missing Stortinget hearings subsection heading")
	}

	hs := data.HearingsSummary()
	if hs.HearingsHTTP500NoData != 106 {
		t.Errorf("HearingsSummary().HearingsHTTP500NoData = %d, want 106", hs.HearingsHTTP500NoData)
	}
	if vm.HearingHTTP500Count != hs.HearingsHTTP500NoData {
		t.Errorf("vm.HearingHTTP500Count = %d, want %d", vm.HearingHTTP500Count, hs.HearingsHTTP500NoData)
	}
	for _, want := range []string{
		itoa(hs.HearingsHTTP500NoData) + " høringer mangler",
		"HTTP 500",
		"bare de " + thousands(hs.HearingsWithSubmissions) + " høringene",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/folg-pengene Step 2 must disclose %q so readers are not misled about the 106 HTTP-500 hearings gap", want)
		}
	}

	for _, org := range topOrgs {
		if !strings.Contains(body, org.Organisation) {
			t.Errorf("/folg-pengene missing top hearing organisation %q", org.Organisation)
		}
	}
}

func TestFolgPengeneStep2IncludesOralAndWrittenHearings(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/folg-pengene", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /folg-pengene status = %d, want 200", w.Code)
	}
	body := squash(w.Body.String())
	hs := data.HearingsSummary()

	for _, want := range []string{
		itoa(hs.OralHearings) + " høringer med muntlig program",
		thousands(hs.OralAppearances) + " muntlige høringsopptredener",
		thousands(hs.OralOrgs) + " ulike organisasjoner",
		thousands(hs.Submissions) + " skriftlige innspill",
		thousands(hs.WrittenOrgs) + " ulike organisasjoner",
		thousands(hs.CombinedOrgs) + " samlet ulike organisasjoner",
		"Muntlig",
		"Skriftlig",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/folg-pengene Step 2 missing oral/written datum %q", want)
		}
	}
}

func TestFolgPengeneSingularHearingInflections(t *testing.T) {
	tmpl := template.Must(template.New("folg_pengene.html.tmpl").Funcs(template.FuncMap{
		"year":              currentYear,
		"asset":             withVersion,
		"coreNav":           coreNavLinks,
		"isNavDropdownPath": isNavDropdownPath,
		"exploreMenu":       exploreMenuGroups,
		"metaNav":           metaNavLinks,
		"explore":           exploreInfo,
	}).ParseFS(web.Templates, "templates/folg_pengene.html.tmpl", "templates/partials.tmpl"))

	vm := withFolgPengeneInflections(folgPengeneView{
		Meta:                       meta("Følg pengene", "Følg pengene", "/folg-pengene"),
		SnapshotDate:               SnapshotDate,
		HearingSession:             "2026-2027",
		HearingCount:               "1",
		HearingCountRaw:            1,
		HearingWithOralCount:       1,
		HearingOralAppearances:     "1",
		HearingOralAppearancesRaw:  1,
		HearingOralOrgCount:        "1",
		HearingOralOrgCountRaw:     1,
		HearingWithSubsCount:       "1",
		HearingWithSubsCountRaw:    1,
		HearingHTTP500Count:        1,
		HearingSubmissionCount:     "1",
		HearingSubmissionCountRaw:  1,
		HearingOrgCount:            "1",
		HearingOrgCountRaw:         1,
		HearingCombinedOrgCount:    "1",
		HearingCombinedOrgCountRaw: 1,
	})

	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "folg_pengene.html.tmpl", vm); err != nil {
		t.Fatalf("execute folg_pengene.html.tmpl: %v", err)
	}
	plain := squash(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(html.UnescapeString(buf.String()), " "))
	for _, bad := range []string{
		"1 muntlige høringsopptredener",
		"1 ulike organisasjoner",
		"1 skriftlige innspill",
		"1 høringer",
		"de 1 høringene",
	} {
		if strings.Contains(plain, bad) {
			t.Errorf("folg_pengene.html.tmpl with count=1 rendered ungrammatical %q", bad)
		}
	}
	for _, want := range []string{
		"1 muntlig høringsopptreden",
		"1 ulik organisasjon",
		"1 samlet ulik organisasjon",
		"1 skriftlig innspill",
		"1 høring",
		"den ene høringen",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("folg_pengene.html.tmpl with count=1 missing singular %q", want)
		}
	}
}
