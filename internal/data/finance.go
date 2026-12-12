package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// The party-finance index is generated data, not source: it is fetched from SSB
// table 11233 by tools/analytics/build_finance_index.py and committed, so the
// numbers can be re-derived and a stale index is visible as stale (see
// Source.RetrievedAt).
//
// It exists because the dataset could say what the parties promise and how they
// vote, but not who pays for them. Every statement about public money in this
// project rested on documents; this is the state's own annual accounts, per party
// per year, in kroner.
//
// What it is not: a measure of anonymous donations. SSB has no such field. The
// nearest, FromUncategorised, is a residual for givers outside the other
// categories, and the field comment says so because the temptation to read it as
// anonymity is exactly how this table would be misused.
//
//go:embed finance/index.json
var financeIndexJSON []byte

// PartyFinance is one party's reported accounts for one year, in kroner.
// A nil field means the post is absent from the source for that year, which is
// different from zero: zero income is a claim, an absent post is a gap.
type PartyFinance struct {
	Party              string `json:"party"`
	Year               string `json:"year"`
	Income             *int64 `json:"income"`
	PublicSupport      *int64 `json:"public_support"`
	StateSupport       *int64 `json:"state_support"`
	OwnActivity        *int64 `json:"own_activity"`
	Contributions      *int64 `json:"contributions"`
	FromPrivatePersons *int64 `json:"from_private_persons"`
	FromCompanies      *int64 `json:"from_companies"`
	FromWorkerOrgs     *int64 `json:"from_worker_orgs"`
	FromOtherOrgs      *int64 `json:"from_other_orgs"`
	// FromUncategorised is SSB's "Bidrag fra andre, ikke kategoriserte givere":
	// givers outside the four named categories. It is not an anonymity count.
	FromUncategorised *int64 `json:"from_uncategorised"`
}

// SSBContributionBreakdown exposes SSB 11233's five contribution subtypes (A.3.1–A.3.5)
// alongside A.3 ContributionsTotal for one party-year. Absent posts remain nil.
type SSBContributionBreakdown struct {
	PartyID            string
	Year               string
	FromPrivatePersons *int64
	FromCompanies      *int64
	FromWorkerOrgs     *int64
	FromOtherOrgs      *int64
	FromUncategorised  *int64
	ContributionsTotal *int64
}

// StateShare is the share of income that came from the state, in percent, or -1
// when either figure is absent. Returned as a float so a caller can format it;
// it is never stored, because a stored percentage drifts from its numerator.
func (f PartyFinance) StateShare() float64 {
	if f.Income == nil || f.StateSupport == nil || *f.Income <= 0 {
		return -1
	}
	return 100 * float64(*f.StateSupport) / float64(*f.Income)
}

// ContributionShare is the share of income that came from contributions of any
// kind, in percent, or -1 when a figure is absent.
func (f PartyFinance) ContributionShare() float64 {
	if f.Income == nil || f.Contributions == nil || *f.Income <= 0 {
		return -1
	}
	return 100 * float64(*f.Contributions) / float64(*f.Income)
}

type financeSource struct {
	Table       string `json:"table"`
	Title       string `json:"title"`
	API         string `json:"api"`
	HumanURL    string `json:"human_url"`
	RetrievedAt string `json:"retrieved_at"`
	Unit        string `json:"unit"`
	Note        string `json:"note"`
}

// RegisterYear is one year's contribution figure in kroner.
type RegisterYear struct {
	Year   string `json:"year"`
	Amount int64  `json:"amount"`
}

// RegisterParty is one party's contributions per year, as reported under
// Partiloven. PartyID is empty for a party the dataset does not score; that is
// kept rather than dropped, because the register's total must still reconcile
// against the sum of every party it lists.
type RegisterParty struct {
	Name     string         `json:"name"`
	ListCode string         `json:"list_code"`
	PartyID  string         `json:"party_id"`
	ByYear   []RegisterYear `json:"by_year"`
}

type registerSource struct {
	Name        string `json:"name"`
	API         string `json:"api"`
	HumanURL    string `json:"human_url"`
	RetrievedAt string `json:"retrieved_at"`
	Unit        string `json:"unit"`
	Note        string `json:"note"`
}

type registerMismatch struct {
	Year         string `json:"year"`
	Published    int64  `json:"published"`
	SumOfParties int64  `json:"sum_of_parties"`
}

// RegisterDonor is one statutory contribution reported under Partiloven §§ 18–20.
// Street addresses (ContributorAddress) are stripped at ingestion and never stored.
type RegisterDonor struct {
	ContributorName string `json:"contributor_name"`
	PartyID         string `json:"party_id"`
	PartyName       string `json:"party_name"`
	PartyLevel      string `json:"party_level"`
	Amount          int64  `json:"amount"`
	Year            string `json:"year"`
}

type registerLevelSummaryRow struct {
	PartyID            string `json:"party_id"`
	Year               string `json:"year"`
	CentralTotal       int64  `json:"central_total"`
	RegionalLocalTotal int64  `json:"regional_local_total"`
	AllLevelTotal      int64  `json:"all_level_total"`
	CentralCount       int    `json:"central_count"`
	RegionalLocalCount int    `json:"regional_local_count"`
	DonorCount         int    `json:"donor_count"`
}

// PartyLevelTotals compares central-party vs regional/local/youth statutory donations
// for one canonical party in a given year.
type PartyLevelTotals struct {
	PartyID            string
	Year               string
	CentralTotal       int64
	RegionalLocalTotal int64
	AllLevelTotal      int64
	CentralCount       int
	RegionalLocalCount int
	DonorCount         int
}

// MultiPartyDonor aggregates statutory donations from one named donor that gave
// to at least two canonical parties.
type MultiPartyDonor struct {
	NormalizedName string
	DonorName      string
	PartyTotals    map[string]int64
	PartyCount     int
	TotalAmount    int64
	DonationCount  int
	Years          []string
}

// registerBlock is the second money source. It is a separate block from the SSB
// rows on purpose: SSB reports the parties' annual accounts, the register reports
// individual contributions above the statutory threshold. Same kroner, two
// definitions. Adding them, or treating one as a subset of the other, would be
// wrong, so nothing in this package does.
type registerBlock struct {
	Source               registerSource            `json:"source"`
	TotalsByYear         []RegisterYear            `json:"totals_by_year"`
	Parties              []RegisterParty           `json:"parties"`
	CentralDonors        []RegisterDonor           `json:"central_donors"`
	AllLevelDonors       []RegisterDonor           `json:"all_level_donors"`
	AllLevelSummary      []registerLevelSummaryRow `json:"all_level_summary"`
	MismatchedYears      []registerMismatch        `json:"mismatched_years"`
	MissingScoredParties []string                  `json:"missing_scored_parties"`
}

type financeIndexFile struct {
	Source  financeSource     `json:"source"`
	Posts   map[string]string `json:"posts"`
	Parties map[string]struct {
		SSBCode string `json:"ssb_code"`
	} `json:"parties"`
	Years    []string       `json:"years"`
	Rows     []PartyFinance `json:"rows"`
	Register registerBlock  `json:"register"`
}

var financeIndexDoc = mustLoadFinance()

func mustLoadFinance() financeIndexFile {
	var idx financeIndexFile
	if err := json.Unmarshal(financeIndexJSON, &idx); err != nil {
		// Same reasoning as the vote index: the generator is in the repo and its
		// output is committed, so a malformed file is a build defect.
		panic(fmt.Sprintf("internal/data/finance/index.json is not valid: %v", err))
	}
	if len(idx.Rows) == 0 {
		panic("internal/data/finance/index.json holds no rows; run tools/analytics/build_finance_index.py")
	}
	if idx.Source.RetrievedAt == "" || idx.Source.API == "" {
		panic("internal/data/finance/index.json has no provenance; a number without a source is not usable")
	}
	if len(idx.Register.TotalsByYear) == 0 {
		panic("internal/data/finance/index.json has no register block; run tools/analytics/build_finance_index.py")
	}
	if len(idx.Register.CentralDonors) == 0 {
		panic("internal/data/finance/index.json has no register central_donors; run tools/analytics/build_finance_index.py")
	}
	if len(idx.Register.AllLevelDonors) == 0 {
		panic("internal/data/finance/index.json has no register all_level_donors; run tools/analytics/build_finance_index.py")
	}
	if len(idx.Register.MismatchedYears) > 0 {
		// A register that does not reconcile is stored so the defect is visible,
		// but it must not load silently into a page that prints shares.
		panic(fmt.Sprintf("register does not reconcile in %d year(s); fix the fetch before building", len(idx.Register.MismatchedYears)))
	}
	return idx
}

// PartyFinances returns every party-year, oldest first then by party id, so a
// page renders deterministically.
func PartyFinances() []PartyFinance { return financeIndexDoc.Rows }

// FinanceYears returns the years the index covers, oldest first.
func FinanceYears() []string { return financeIndexDoc.Years }

// FinanceSource returns the provenance of the index: the table, the API it came
// from, and the date it was read.
func FinanceSource() (table, api, humanURL, retrievedAt, unit string) {
	s := financeIndexDoc.Source
	return s.Table, s.API, s.HumanURL, s.RetrievedAt, s.Unit
}

// FinanceFor returns one party's accounts for one year, and whether a row exists.
// An absent row is a party that filed no accounts that year, not zero income.
func FinanceFor(partyID, year string) (PartyFinance, bool) {
	for _, r := range financeIndexDoc.Rows {
		if r.Party == partyID && r.Year == year {
			return r, true
		}
	}
	return PartyFinance{}, false
}

// SSBContributionSubtypes returns SSB 11233's contribution breakdown (A.3.1–A.3.5
// and total A.3) for one party and year, preserving nil for absent posts.
func SSBContributionSubtypes(partyID, year string) (SSBContributionBreakdown, bool) {
	if partyID == "" || year == "" {
		return SSBContributionBreakdown{}, false
	}
	f, ok := FinanceFor(partyID, year)
	if !ok {
		return SSBContributionBreakdown{}, false
	}
	return SSBContributionBreakdown{
		PartyID:            f.Party,
		Year:               f.Year,
		FromPrivatePersons: f.FromPrivatePersons,
		FromCompanies:      f.FromCompanies,
		FromWorkerOrgs:     f.FromWorkerOrgs,
		FromOtherOrgs:      f.FromOtherOrgs,
		FromUncategorised:  f.FromUncategorised,
		ContributionsTotal: f.Contributions,
	}, true
}

// RegisterTotals returns the published contribution total per year, oldest first.
func RegisterTotals() []RegisterYear { return financeIndexDoc.Register.TotalsByYear }

// RegisterParties returns every party the register lists, with its per-year
// contributions.
func RegisterParties() []RegisterParty { return financeIndexDoc.Register.Parties }

// RegisterSourceInfo returns the register's provenance.
func RegisterSourceInfo() (name, api, humanURL, retrievedAt, note string) {
	s := financeIndexDoc.Register.Source
	return s.Name, s.API, s.HumanURL, s.RetrievedAt, s.Note
}

// RegisterFor returns one party's registered contributions for one year.
func RegisterFor(partyID, year string) (int64, bool) {
	for _, p := range financeIndexDoc.Register.Parties {
		if p.PartyID != partyID || p.PartyID == "" {
			continue
		}
		for _, r := range p.ByYear {
			if r.Year == year {
				return r.Amount, true
			}
		}
	}
	return 0, false
}

func sortRegisterDonors(donors []RegisterDonor) {
	sort.Slice(donors, func(i, j int) bool {
		if donors[i].Year != donors[j].Year {
			return donors[i].Year > donors[j].Year
		}
		if donors[i].PartyID != donors[j].PartyID {
			return donors[i].PartyID < donors[j].PartyID
		}
		if donors[i].Amount != donors[j].Amount {
			return donors[i].Amount > donors[j].Amount
		}
		if donors[i].ContributorName != donors[j].ContributorName {
			return donors[i].ContributorName < donors[j].ContributorName
		}
		if donors[i].PartyLevel != donors[j].PartyLevel {
			return donors[i].PartyLevel < donors[j].PartyLevel
		}
		return donors[i].PartyName < donors[j].PartyName
	})
}

// RegisterCentralDonors returns statutory central-party donations for one party
// and year (or all donor years when year is empty), ordered deterministically
// by year descending, amount descending, and contributor name.
func RegisterCentralDonors(partyID, year string) []RegisterDonor {
	if partyID == "" {
		return nil
	}
	var out []RegisterDonor
	for _, d := range financeIndexDoc.Register.CentralDonors {
		if d.PartyID != partyID {
			continue
		}
		if year != "" && d.Year != year {
			continue
		}
		out = append(out, d)
	}
	sortRegisterDonors(out)
	return out
}

// RegisterCentralDonorsByYear returns all statutory central-party donations for
// a given year across all parties, ordered deterministically by party id, amount
// descending, and contributor name.
func RegisterCentralDonorsByYear(year string) []RegisterDonor {
	if year == "" {
		return nil
	}
	var out []RegisterDonor
	for _, d := range financeIndexDoc.Register.CentralDonors {
		if d.Year == year {
			out = append(out, d)
		}
	}
	sortRegisterDonors(out)
	return out
}

// RegisterAllLevelDonors returns statutory donations across all party levels
// (central, county, municipal, and youth branches) for one party and year
// (or all donor years when year is empty), ordered deterministically.
func RegisterAllLevelDonors(partyID, year string) []RegisterDonor {
	if partyID == "" {
		return nil
	}
	var out []RegisterDonor
	for _, d := range financeIndexDoc.Register.AllLevelDonors {
		if d.PartyID != partyID {
			continue
		}
		if year != "" && d.Year != year {
			continue
		}
		out = append(out, d)
	}
	sortRegisterDonors(out)
	return out
}

// RegisterAllLevelDonorsByYear returns all statutory donations across all party
// levels for a given year, ordered deterministically.
func RegisterAllLevelDonorsByYear(year string) []RegisterDonor {
	if year == "" {
		return nil
	}
	var out []RegisterDonor
	for _, d := range financeIndexDoc.Register.AllLevelDonors {
		if d.Year == year {
			out = append(out, d)
		}
	}
	sortRegisterDonors(out)
	return out
}

// RegisterLevelTotals derives central vs regional/local/youth statutory totals
// per party for a given year from all_level_donors, ordered by AllLevelTotal
// descending then PartyID ascending.
func RegisterLevelTotals(year string) []PartyLevelTotals {
	if year == "" {
		return nil
	}
	const centralLevel = "Sentral partiorganisasjon"
	grouped := map[string]*PartyLevelTotals{}
	for _, d := range financeIndexDoc.Register.AllLevelDonors {
		if d.Year != year || d.PartyID == "" {
			continue
		}
		rec := grouped[d.PartyID]
		if rec == nil {
			rec = &PartyLevelTotals{PartyID: d.PartyID, Year: year}
			grouped[d.PartyID] = rec
		}
		if d.PartyLevel == centralLevel {
			rec.CentralTotal += d.Amount
			rec.CentralCount++
		} else {
			rec.RegionalLocalTotal += d.Amount
			rec.RegionalLocalCount++
		}
		rec.AllLevelTotal += d.Amount
		rec.DonorCount++
	}
	if len(grouped) == 0 {
		return nil
	}
	out := make([]PartyLevelTotals, 0, len(grouped))
	for _, rec := range grouped {
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AllLevelTotal != out[j].AllLevelTotal {
			return out[i].AllLevelTotal > out[j].AllLevelTotal
		}
		return out[i].PartyID < out[j].PartyID
	})
	return out
}

func normalizeDonorName(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

// MultiPartyDonors aggregates named statutory donors that gave to >= 2 canonical
// parties across the specified years (or all register donor years when years is empty).
func MultiPartyDonors(years []string, includeLocalLevels bool) []MultiPartyDonor {
	yearFilter := map[string]bool{}
	for _, y := range years {
		if strings.TrimSpace(y) != "" {
			yearFilter[strings.TrimSpace(y)] = true
		}
	}

	source := financeIndexDoc.Register.CentralDonors
	if includeLocalLevels {
		source = financeIndexDoc.Register.AllLevelDonors
	}

	type variantStats struct {
		amount int64
		count  int
	}
	type agg struct {
		partyTotals   map[string]int64
		totalAmount   int64
		donationCount int
		years         map[string]bool
		variants      map[string]*variantStats
	}

	byNorm := map[string]*agg{}
	for _, d := range source {
		if len(yearFilter) > 0 && !yearFilter[d.Year] {
			continue
		}
		if d.PartyID == "" || d.Amount <= 0 {
			continue
		}
		norm := normalizeDonorName(d.ContributorName)
		if norm == "" {
			continue
		}
		a := byNorm[norm]
		if a == nil {
			a = &agg{
				partyTotals: map[string]int64{},
				years:       map[string]bool{},
				variants:    map[string]*variantStats{},
			}
			byNorm[norm] = a
		}
		a.partyTotals[d.PartyID] += d.Amount
		a.totalAmount += d.Amount
		a.donationCount++
		if d.Year != "" {
			a.years[d.Year] = true
		}
		disp := strings.Join(strings.Fields(strings.TrimSpace(d.ContributorName)), " ")
		vs := a.variants[disp]
		if vs == nil {
			vs = &variantStats{}
			a.variants[disp] = vs
		}
		vs.amount += d.Amount
		vs.count++
	}

	var out []MultiPartyDonor
	for norm, a := range byNorm {
		if len(a.partyTotals) < 2 {
			continue
		}
		bestName := ""
		var bestAmt int64
		bestCount := 0
		for cand, vs := range a.variants {
			if bestName == "" ||
				vs.amount > bestAmt ||
				(vs.amount == bestAmt && vs.count > bestCount) ||
				(vs.amount == bestAmt && vs.count == bestCount && cand > bestName) {
				bestName = cand
				bestAmt = vs.amount
				bestCount = vs.count
			}
		}
		yrs := make([]string, 0, len(a.years))
		for y := range a.years {
			yrs = append(yrs, y)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(yrs)))
		out = append(out, MultiPartyDonor{
			NormalizedName: norm,
			DonorName:      bestName,
			PartyTotals:    a.partyTotals,
			PartyCount:     len(a.partyTotals),
			TotalAmount:    a.totalAmount,
			DonationCount:  a.donationCount,
			Years:          yrs,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalAmount != out[j].TotalAmount {
			return out[i].TotalAmount > out[j].TotalAmount
		}
		if out[i].PartyCount != out[j].PartyCount {
			return out[i].PartyCount > out[j].PartyCount
		}
		if out[i].DonationCount != out[j].DonationCount {
			return out[i].DonationCount > out[j].DonationCount
		}
		if out[i].DonorName != out[j].DonorName {
			return out[i].DonorName < out[j].DonorName
		}
		return out[i].NormalizedName < out[j].NormalizedName
	})
	return out
}

// RegisterDonorYears returns the years covered by statutory central-party
// donations, newest first.
func RegisterDonorYears() []string {
	seen := map[string]bool{}
	var years []string
	for _, d := range financeIndexDoc.Register.CentralDonors {
		if d.Year != "" && !seen[d.Year] {
			seen[d.Year] = true
			years = append(years, d.Year)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(years)))
	return years
}
