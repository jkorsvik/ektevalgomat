package server

import (
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/analysis"
	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// squash collapses whitespace so a phrase assertion is about the text, not about
// where the template happened to wrap. A line break inside a sentence is not a
// change of meaning, and asserting on raw HTML made this test fail on a wrap.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func getPenger(t *testing.T) string {
	t.Helper()
	h := New(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/penger", nil))
	if w.Code != 200 {
		t.Fatalf("/penger answered %d, want 200", w.Code)
	}
	return w.Body.String()
}

// The page claims its figures come from the index, so the figures are recomputed
// here from the index. A page that renders but prints a number the data does not
// support fails, which is the failure that matters for a money page.
func TestPengerPageRendersAndDerivesItsNumbers(t *testing.T) {
	body := getPenger(t)
	if !strings.Contains(body, "Penger") {
		t.Fatal("/penger rendered without its heading")
	}

	years := data.FinanceYears()
	latest := years[len(years)-1]
	ds := data.Store

	checked := 0
	for _, id := range analysis.PartyIDs(ds) {
		f, ok := data.FinanceFor(id, latest)
		if !ok || f.StateSupport == nil || f.Income == nil {
			continue
		}
		wantState := kronerMill(f.StateSupport)
		wantShare := percent(f.StateShare())
		if !strings.Contains(body, wantState) {
			t.Errorf("party %s: page lacks state support %s (mill)", id, wantState)
		}
		if wantShare != "" && !strings.Contains(body, wantShare+" %") {
			t.Errorf("party %s: page lacks the derived share %s %%", id, wantShare)
		}
		checked++
	}
	if checked < 8 {
		t.Fatalf("only %d parties checked: the assertion is not covering the table", checked)
	}
	t.Logf("%d bytes, %d parties checked for %s", len(body), checked, latest)
}

// The claim "absence is not zero" lives in the formatter, not in the template's
// absent branch. An earlier version of this test checked the page for the absent
// marker, which the matrix renders on a path the formatter never touches, so it
// stayed green when the formatter was mutated to print 0,0. The assertion now sits
// on the function that decides.
func TestKronerMillRendersAbsenceAsEmpty(t *testing.T) {
	if got := kronerMill(nil); got != "" {
		t.Errorf("kronerMill(nil) = %q, want empty: absence must not render as a number", got)
	}
	if got := percent(-1); got != "" {
		t.Errorf("percent(-1) = %q, want empty: a share without a denominator is not 0 %%", got)
	}
	v := int64(133118678)
	if got := kronerMill(&v); got != "133,1" {
		t.Errorf("kronerMill(133118678) = %q, want 133,1 (millions, Norwegian comma)", got)
	}
	zero := int64(0)
	if got := kronerMill(&zero); got != "0,0" {
		t.Errorf("kronerMill(0) = %q, want 0,0: a real zero must still render", got)
	}
}

// And at page level: a party-year the index does not hold must use the absent
// marker. This checks the template, and is kept separate from the formatter test
// above because the two paths are different code.
func TestPengerDoesNotRenderAbsenceAsZero(t *testing.T) {
	body := getPenger(t)
	years := data.FinanceYears()
	missing := 0
	for _, id := range analysis.PartyIDs(data.Store) {
		for _, y := range years {
			if _, ok := data.FinanceFor(id, y); ok {
				continue
			}
			missing++
		}
	}
	if missing == 0 {
		t.Skip("every scored party-year is present, so there is no absence to render")
	}
	if !strings.Contains(body, `<td class="muted">–</td>`) {
		t.Error("page holds an absent party-year but never renders the absent marker")
	}
}

// The caveat is the page's most load-bearing sentence: SSB has no anonymity field,
// so a reader must not read the residual as one. If it disappears in a refactor,
// the page silently claims something the source does not say.
func TestPengerStatesWhatTheSourceCannotAnswer(t *testing.T) {
	body := getPenger(t)
	for _, want := range []string{
		"ingen opplysning om anonyme bidrag",
		"ikke kategoriserte givere",
		"restpost",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not state %q: the residual would read as an anonymity count", want)
		}
	}
}

// Provenance is on the page, so a reader can check the number without the repo.
func TestPengerCarriesItsSource(t *testing.T) {
	body := getPenger(t)
	table, api, human, retrieved, _ := data.FinanceSource()
	if !strings.Contains(body, table) {
		t.Errorf("page does not name table %s", table)
	}
	if !strings.Contains(body, human) {
		t.Errorf("page does not link the human source %s", human)
	}
	if !strings.Contains(body, retrieved) {
		t.Errorf("page does not state when the index was read (%s)", retrieved)
	}
	if api == "" {
		t.Error("index has no API provenance")
	}
}

// The matrix must cover every year the index holds, or a reader sees a shorter
// history than exists without being told.
func TestPengerMatrixCoversEveryYear(t *testing.T) {
	body := getPenger(t)
	years := data.FinanceYears()
	for _, y := range years {
		if !strings.Contains(body, fmt.Sprintf("<th>%s</th>", y)) {
			t.Errorf("year %s is missing from the matrix", y)
		}
	}
}

// The register is a second source with a different definition. The page must show
// it, and must not present it as the same measure as the accounts above.
func TestPengerShowsTheRegisterSeparately(t *testing.T) {
	body := squash(getPenger(t))
	for _, want := range []string{
		"Bidrag registrert etter partiloven",
		"legges aldri sammen",
		"ikke et delsett",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not state %q: the two money sources would read as one", want)
		}
	}
	// Every published year total must be on the page, derived from the index.
	for _, r := range data.RegisterTotals() {
		if !strings.Contains(body, r.Year) {
			t.Errorf("register year %s is missing", r.Year)
		}
		amount := r.Amount
		if !strings.Contains(body, kronerMill(&amount)) {
			t.Errorf("register total for %s (%s mill) is missing", r.Year, kronerMill(&amount))
		}
	}
	// The obsolete 500 paragraph must be gone, replaced by the Partiloven central-party donors table.
	if strings.Contains(body, "500 for hver parameterkombinasjon") || strings.Contains(body, "Giverlisten per bidrag er ikke med") {
		t.Error("page still contains obsolete 500 refusal paragraph")
	}
	for _, want := range []string{
		"Største registrerte givere til sentralleddet (Partiloven)",
		"partifinansiering.no",
		"Sentral partiorganisasjon",
		"Lokallag og ungdomspartier",
		"gateadresser er utelatt",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not state %q", want)
		}
	}
}

func TestPengerRendersCentralPartyDonorsSymmetrically(t *testing.T) {
	raw := getPenger(t)
	body := squash(raw)

	if !strings.Contains(raw, `<h3 id="givere">Største registrerte givere til sentralleddet (Partiloven)</h3>`) {
		t.Error(`/penger missing <h3 id="givere">Største registrerte givere til sentralleddet (Partiloven)</h3>`)
	}
	if strings.Contains(raw, "ContributorAddress") {
		t.Error("/penger leaked ContributorAddress")
	}

	// All 9 parties must have their top 2025 statutory central donor displayed symmetrically.
	for _, p := range data.Store.Parties {
		donors2025 := data.RegisterCentralDonors(p.ID, "2025")
		if len(donors2025) == 0 {
			t.Fatalf("no 2025 donors for %s", p.ID)
		}
		top := donors2025[0]
		if !strings.Contains(body, top.ContributorName) {
			t.Errorf("/penger missing top 2025 donor %q for party %s", top.ContributorName, p.ID)
		}
		if !strings.Contains(raw, nok(top.Amount)) {
			t.Errorf("/penger missing top 2025 donor amount %s for party %s (%s)", nok(top.Amount), p.ID, top.ContributorName)
		}
	}

	// 2024 central donors must live inside a collapsed <details> (no `open` attribute).
	if !strings.Contains(raw, `<details class="donor-year-details">`) {
		t.Error("/penger missing collapsed <details class=\"donor-year-details\"> for 2024 donors")
	}
	if strings.Contains(raw, `<details class="donor-year-details" open`) {
		t.Error("/penger 2024 donor <details> must be collapsed by default")
	}
	donors2024 := data.RegisterCentralDonors("ap", "2024")
	if len(donors2024) == 0 || !strings.Contains(body, donors2024[0].ContributorName) {
		t.Errorf("/penger missing 2024 central donor %q inside 2024 details", donors2024[0].ContributorName)
	}
}

// The per-party register figures must be the ones the register published, not a
// figure derived from the accounts table above.
func TestPengerRegisterPartyFiguresComeFromTheRegister(t *testing.T) {
	body := getPenger(t)
	years := data.RegisterTotals()
	latest := years[len(years)-1].Year
	checked := 0
	for _, p := range data.Store.Parties {
		amount, ok := data.RegisterFor(p.ID, latest)
		if !ok {
			continue
		}
		v := amount
		if !strings.Contains(body, kronerMill(&v)) {
			t.Errorf("party %s: register figure %s mill for %s is missing", p.ID, kronerMill(&v), latest)
		}
		checked++
	}
	if checked < 8 {
		t.Fatalf("only %d parties checked", checked)
	}
	if got := strings.Count(body, `class="viz-stack-track"`); got != checked {
		t.Errorf("/penger renders %d stacked income composition tracks, want %d", got, checked)
	}
}

func TestSelectFinancePartiesHandlesEmptyYears(t *testing.T) {
	short := map[string]string{"ap": "Ap", "h": "H"}
	name := map[string]string{"ap": "Arbeiderpartiet", "h": "Høyre"}
	alwaysTrue := func(id, year string) bool { return true }

	for _, years := range [][]string{nil, {}} {
		got := selectFinanceParties([]string{"ap", "h"}, years, short, name, alwaysTrue)
		if len(got) != 0 {
			t.Errorf("selectFinanceParties with empty years = %v, want empty", got)
		}
	}

	got := selectFinanceParties([]string{"ap", "h"}, []string{"2022", "2023"}, short, name, func(id, year string) bool {
		return id == "h" && year == "2023"
	})
	if len(got) != 1 || got[0].ID != "h" {
		t.Errorf("selectFinanceParties late-year match = %v, want [h]", got)
	}
}

func TestPengerExploreContractReflectsStatutoryDonorsAndRemainingGap(t *testing.T) {
	body := squash(getPenger(t))
	if strings.Contains(body, "ikke hvem som ga det") {
		t.Error(`/penger still renders stale claim "ikke hvem som ga det"`)
	}
	for _, want := range []string{
		"SSB tabell 11233",
		"Partiloven",
		"sentralleddet",
		"2024–2025",
		"under terskelen",
		"lokallag",
		"ungdomspartier",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/penger explore contract missing %q", want)
		}
	}
}

func TestPengerSSBSubtypesLevelTotalsMultiPartyAndHearingOverlaps(t *testing.T) {
	raw := getPenger(t)
	body := squash(raw)

	// 1. SSB 11233 contribution subtypes for 2025 across all 9 parties.
	for _, want := range []string{
		"Bidrag etter givertype i SSB-regnskapet",
		"Privatpersoner",
		"Kommersielle foretak",
		"Arbeidslivsorganisasjoner",
		"Andre organisasjoner",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/penger missing SSB subtype heading/column %q", want)
		}
	}
	for _, p := range data.Store.Parties {
		sub, ok := data.SSBContributionSubtypes(p.ID, "2025")
		if !ok || sub.FromCompanies == nil || sub.FromWorkerOrgs == nil || sub.FromPrivatePersons == nil {
			t.Fatalf("missing 2025 SSBContributionSubtypes for %s", p.ID)
		}
		if !strings.Contains(raw, nok(*sub.FromPrivatePersons)) {
			t.Errorf("/penger missing 2025 private persons contribution %s for %s", nok(*sub.FromPrivatePersons), p.ID)
		}
		if !strings.Contains(raw, nok(*sub.FromCompanies)) {
			t.Errorf("/penger missing 2025 commercial companies contribution %s for %s", nok(*sub.FromCompanies), p.ID)
		}
	}

	// 2. Central vs regional/local/youth totals (2025 & 2024).
	for _, want := range []string{
		"Sentralledd mot fylkes-, lokal- og ungdomslag",
		"27,2 %",
		"28,4 %",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/penger missing level breakdown datum %q", want)
		}
	}
	for _, wantAmt := range []int64{125089687, 46736397, 171826084, 74919513, 29688796, 104608309} {
		if !strings.Contains(raw, nok(wantAmt)) {
			t.Errorf("/penger missing register level total %s", nok(wantAmt))
		}
	}

	// 3. Multi-party donors (2024–2025).
	for _, want := range []string{
		"Givere som støtter flere partier (2024–2025)",
		"Kistefos AS",
		"Canica AS",
		"Sundt AS",
		"Landsorganisasjonen i Norge",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/penger missing multi-party donor datum %q", want)
		}
	}

	// 4. Donor-hearing overlaps with central vs youth/local distinction and InfluenceDisclaimer.
	for _, want := range []string{
		"Givere som også deltar i Stortingets åpne høringer",
		"Landsrådet for Norges Barne- og Ungdomsorganisasjoner",
		"Fagforbundet",
		"Fellesforbundet",
		data.InfluenceDisclaimer,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/penger missing donor-hearing overlap datum %q", want)
		}
	}
}
