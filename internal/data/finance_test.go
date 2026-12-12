package data

import (
	"strconv"
	"strings"
	"testing"
)

// The finance index is a copy of someone else's numbers, so the tests here are
// about the copy being faithful and usable, not about the numbers being right.
// The source is authoritative; what can go wrong is my reading of it.
func TestFinanceIndexReconciles(t *testing.T) {
	rows := PartyFinances()
	if len(rows) < 100 {
		t.Fatalf("only %d party-years: the index is too thin to be the money layer", len(rows))
	}
	checked, unchecked := 0, 0
	for _, r := range rows {
		if r.Income == nil {
			t.Errorf("%s %s has no income figure but was stored as a row", r.Party, r.Year)
			continue
		}
		if r.PublicSupport != nil && r.OwnActivity != nil && r.Contributions != nil {
			sum := *r.PublicSupport + *r.OwnActivity + *r.Contributions
			// SSB rounds to whole kroner, so a few kroner of residual is rounding.
			if diff := sum - *r.Income; diff > 10 || diff < -10 {
				t.Errorf("%s %s: public+own+contributions = %d, income = %d (diff %d)",
					r.Party, r.Year, sum, *r.Income, diff)
			}
			checked++
		} else {
			unchecked++
		}
		if r.Contributions != nil {
			subs := []*int64{r.FromPrivatePersons, r.FromCompanies, r.FromWorkerOrgs, r.FromOtherOrgs, r.FromUncategorised}
			var sum int64
			present := false
			for _, s := range subs {
				if s != nil {
					sum += *s
					present = true
				}
			}
			if present {
				if diff := sum - *r.Contributions; diff > 10 || diff < -10 {
					t.Errorf("%s %s: contribution subtypes = %d, contributions = %d (diff %d)",
						r.Party, r.Year, sum, *r.Contributions, diff)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no row had the three top-level posts: the reconciliation checked nothing")
	}
	t.Logf("%d rows, %d fully reconciled, %d with an absent top-level post", len(rows), checked, unchecked)
}

func TestFinanceValuesAreNonNegative(t *testing.T) {
	for _, r := range PartyFinances() {
		for name, v := range map[string]*int64{
			"income": r.Income, "public": r.PublicSupport, "state": r.StateSupport,
			"own": r.OwnActivity, "contributions": r.Contributions,
			"persons": r.FromPrivatePersons, "companies": r.FromCompanies,
			"worker orgs": r.FromWorkerOrgs, "other orgs": r.FromOtherOrgs,
			"uncategorised": r.FromUncategorised,
		} {
			if v != nil && *v < 0 {
				t.Errorf("%s %s: %s is negative (%d)", r.Party, r.Year, name, *v)
			}
		}
	}
}

func TestFinanceCoversEveryScoredParty(t *testing.T) {
	known := map[string]bool{}
	for _, p := range Store.Parties {
		known[p.ID] = true
	}
	seen := map[string]int{}
	for _, r := range PartyFinances() {
		if !known[r.Party] {
			t.Errorf("row for unknown party %q", r.Party)
		}
		seen[r.Party]++
	}
	for id := range known {
		if seen[id] < 10 {
			t.Errorf("party %s has %d party-years; the money layer is missing for it", id, seen[id])
		}
	}
}

func TestFinanceYearsAreOrderedAndContiguous(t *testing.T) {
	years := FinanceYears()
	if len(years) < 15 {
		t.Fatalf("only %d years", len(years))
	}
	for i, y := range years {
		n, err := strconv.Atoi(y)
		if err != nil {
			t.Fatalf("year %q is not a number", y)
		}
		if i == 0 {
			continue
		}
		prev, _ := strconv.Atoi(years[i-1])
		if n != prev+1 {
			t.Errorf("years jump from %d to %d: a missing year would be invisible in the page", prev, n)
		}
	}
}

// The share is derived, so it must follow its inputs rather than be stored.
func TestStateShareFollowsItsInputs(t *testing.T) {
	income, state := int64(1000), int64(250)
	f := PartyFinance{Income: &income, StateSupport: &state}
	if got := f.StateShare(); got != 25 {
		t.Errorf("StateShare = %v, want 25", got)
	}
	// No income means no denominator, and a silent 0 would read as "no state money".
	if got := (PartyFinance{StateSupport: &state}).StateShare(); got != -1 {
		t.Errorf("StateShare without income = %v, want -1", got)
	}
	zero := int64(0)
	if got := (PartyFinance{Income: &zero, StateSupport: &state}).StateShare(); got != -1 {
		t.Errorf("StateShare with zero income = %v, want -1", got)
	}
	if got := (PartyFinance{Income: &income, Contributions: &state}).ContributionShare(); got != 25 {
		t.Errorf("ContributionShare = %v, want 25", got)
	}
}

// A number without a source is not usable in this project, so provenance is
// asserted rather than assumed.
func TestFinanceCarriesProvenance(t *testing.T) {
	table, api, human, retrieved, unit := FinanceSource()
	if table != "11233" {
		t.Errorf("table = %q, want 11233", table)
	}
	if api == "" || human == "" {
		t.Errorf("no URL for the source: api=%q human=%q", api, human)
	}
	if retrieved == "" {
		t.Error("no retrieved_at: the index cannot be shown to be current")
	}
	if unit != "kroner" {
		t.Errorf("unit = %q, want kroner", unit)
	}
}

func TestFinanceForFindsAndMisses(t *testing.T) {
	if _, ok := FinanceFor("finnes-ikke", "2024"); ok {
		t.Error("FinanceFor found a party that does not exist")
	}
	years := FinanceYears()
	last := years[len(years)-1]
	f, ok := FinanceFor("ap", last)
	if !ok {
		t.Fatalf("ap %s not found", last)
	}
	if f.Income == nil || *f.Income == 0 {
		t.Errorf("ap %s has no income: the row exists but carries nothing", last)
	}
}

// The register publishes a per-party breakdown and a yearly total. The builder
// checks they agree; this re-checks it from the stored artefact, so a hand-edited
// or half-regenerated index cannot pass on the generator's word alone.
func TestRegisterReconcilesAgainstItsOwnTotals(t *testing.T) {
	totals := RegisterTotals()
	parties := RegisterParties()
	if len(totals) < 10 || len(parties) < 10 {
		t.Fatalf("register block is thin: %d years, %d parties", len(totals), len(parties))
	}
	sums := map[string]int64{}
	for _, p := range parties {
		for _, r := range p.ByYear {
			sums[r.Year] += r.Amount
		}
	}
	for _, tot := range totals {
		if got := sums[tot.Year]; got != tot.Amount {
			t.Errorf("year %s: parties sum to %d, published total %d", tot.Year, got, tot.Amount)
		}
	}
	t.Logf("%d years, %d parties, all reconciled", len(totals), len(parties))
}

// Every scored party must be reachable in the register, or a page comparing
// donations per party would silently omit one.
func TestRegisterCoversEveryScoredParty(t *testing.T) {
	for _, p := range Store.Parties {
		found := false
		for _, rp := range RegisterParties() {
			if rp.PartyID == p.ID && len(rp.ByYear) > 0 {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("party %s is absent from the register block", p.ID)
		}
	}
}

// The register and SSB measure different things. This asserts the distinction
// stays visible in the data rather than only in a comment: if a later change ever
// folds one into the other, the two figures would converge and this fails.
func TestRegisterIsNotTheSSBContributionFigure(t *testing.T) {
	latest := FinanceYears()[len(FinanceYears())-1]
	totals := RegisterTotals()
	var registerTotal int64
	for _, r := range totals {
		if r.Year == latest {
			registerTotal = r.Amount
		}
	}
	if registerTotal == 0 {
		t.Fatalf("no register total for %s", latest)
	}
	var ssbTotal int64
	for _, r := range PartyFinances() {
		if r.Year == latest && r.Contributions != nil {
			ssbTotal += *r.Contributions
		}
	}
	if ssbTotal == 0 {
		t.Fatalf("no SSB contribution figure for %s", latest)
	}
	if registerTotal == ssbTotal {
		t.Errorf("%s: register total and SSB contributions are identical (%d); they are different measures and must not be conflated",
			latest, registerTotal)
	}
	t.Logf("%s: register %d kroner, SSB contributions %d kroner", latest, registerTotal, ssbTotal)
}

func TestRegisterCarriesProvenance(t *testing.T) {
	name, api, human, retrieved, note := RegisterSourceInfo()
	if name == "" || api == "" || human == "" || retrieved == "" {
		t.Errorf("incomplete register provenance: name=%q api=%q human=%q retrieved=%q", name, api, human, retrieved)
	}
	if !strings.Contains(note, "never added") {
		t.Errorf("register note does not say the two measures are not added: %q", note)
	}
}

func TestRegisterForFindsAndMisses(t *testing.T) {
	if _, ok := RegisterFor("finnes-ikke", "2025"); ok {
		t.Error("RegisterFor found a party that does not exist")
	}
	if _, ok := RegisterFor("", "2025"); ok {
		t.Error("RegisterFor matched an empty party id: unlisted parties must not answer for one")
	}
	if v, ok := RegisterFor("ap", "2025"); !ok || v == 0 {
		t.Errorf("ap 2025 = %d, %v; want a positive figure", v, ok)
	}
}

func TestRegisterCentralDonorsCoversAllNinePartiesAndYears(t *testing.T) {
	years := RegisterDonorYears()
	if len(years) < 2 {
		t.Fatalf("RegisterDonorYears() = %v, want at least 2025 and 2024", years)
	}
	if years[0] != "2025" {
		t.Errorf("RegisterDonorYears()[0] = %q, want 2025 (newest first)", years[0])
	}
	seenYears := map[string]bool{}
	for _, y := range years {
		seenYears[y] = true
	}
	for _, wantYear := range []string{"2024", "2025"} {
		if !seenYears[wantYear] {
			t.Errorf("RegisterDonorYears() missing %s: %v", wantYear, years)
		}
	}

	known := map[string]bool{}
	for _, p := range Store.Parties {
		known[p.ID] = true
	}

	for _, yr := range []string{"2025", "2024"} {
		byYear := RegisterCentralDonorsByYear(yr)
		if len(byYear) == 0 {
			t.Fatalf("RegisterCentralDonorsByYear(%q) is empty", yr)
		}
		for i, d := range byYear {
			if !known[d.PartyID] {
				t.Errorf("%s donor %q has unknown or non-canonical party_id %q", yr, d.ContributorName, d.PartyID)
			}
			if d.ContributorName == "" {
				t.Errorf("%s party %s has donor with empty name", yr, d.PartyID)
			}
			if d.Amount <= 0 {
				t.Errorf("%s party %s donor %q has non-positive amount %d", yr, d.PartyID, d.ContributorName, d.Amount)
			}
			if d.PartyLevel != "Sentral partiorganisasjon" {
				t.Errorf("%s donor %q has party_level %q, want Sentral partiorganisasjon", yr, d.ContributorName, d.PartyLevel)
			}
			if d.Year != yr {
				t.Errorf("RegisterCentralDonorsByYear(%q) returned donor with year %q", yr, d.Year)
			}
			if i > 0 {
				prev := byYear[i-1]
				if prev.PartyID > d.PartyID ||
					(prev.PartyID == d.PartyID && prev.Amount < d.Amount) ||
					(prev.PartyID == d.PartyID && prev.Amount == d.Amount && prev.ContributorName > d.ContributorName) {
					t.Errorf("%s central donors not deterministically sorted at index %d: prev=%+v cur=%+v", yr, i, prev, d)
				}
			}
		}

		for _, p := range Store.Parties {
			partyDonors := RegisterCentralDonors(p.ID, yr)
			if len(partyDonors) == 0 {
				t.Errorf("party %s has 0 central donors in %s", p.ID, yr)
			}
			for i, d := range partyDonors {
				if d.PartyID != p.ID || d.Year != yr {
					t.Errorf("RegisterCentralDonors(%q, %q) returned %+v", p.ID, yr, d)
				}
				if i > 0 && partyDonors[i-1].Amount < d.Amount {
					t.Errorf("RegisterCentralDonors(%q, %q) not sorted descending by amount", p.ID, yr)
				}
			}
		}
	}

	if got := RegisterCentralDonors("finnes-ikke", "2025"); len(got) != 0 {
		t.Errorf("RegisterCentralDonors(finnes-ikke) = %v, want empty", got)
	}
	if got := RegisterCentralDonors("", "2025"); len(got) != 0 {
		t.Errorf("RegisterCentralDonors(empty) = %v, want empty", got)
	}
	if got := RegisterCentralDonorsByYear(""); len(got) != 0 {
		t.Errorf("RegisterCentralDonorsByYear(empty) = %v, want empty", got)
	}
	if got := RegisterCentralDonorsByYear("1999"); len(got) != 0 {
		t.Errorf("RegisterCentralDonorsByYear(1999) = %v, want empty", got)
	}
}

func TestRegisterCentralDonorsStripsAddressesAndPrivateFields(t *testing.T) {
	raw := string(financeIndexJSON)
	for _, forbidden := range []string{"ContributorAddress", "contributor_address", "PostCode", "post_code"} {
		if strings.Contains(raw, forbidden) {
			t.Errorf("finance/index.json contains forbidden private field %q", forbidden)
		}
	}
	for _, yr := range RegisterDonorYears() {
		for _, d := range RegisterCentralDonorsByYear(yr) {
			// Guard against accidental street address / postal code concatenation in contributor_name.
			if strings.Contains(d.ContributorName, "\n") {
				t.Errorf("donor %q contains newline", d.ContributorName)
			}
		}
	}
	_, _, _, _, note := RegisterSourceInfo()
	if !strings.Contains(note, "Partiloven") || !strings.Contains(note, "Sentral partiorganisasjon") {
		t.Errorf("register note does not explain Partiloven central-party scope: %q", note)
	}
}
