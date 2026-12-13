package server

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/analysis"
	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// The money view: who paid for the parties, per year, from SSB's annual party
// accounts. Everything is derived from the finance index at request time.
//
// Two choices shape the page. First, kroner are shown in millions with one
// decimal, because the useful comparison is between parties and between years, and
// nine-digit numbers defeat that. Second, a share is always shown next to the
// absolute figure it comes from: state support of 133 million is a different fact
// for a party with 270 million in income than for one with 60, and a page that
// prints only the absolute invites the wrong comparison.
//
// The page states what the source cannot answer. SSB has no field for anonymous
// donations, so this page does not claim one, and says so where a reader would
// otherwise assume the gap is my omission.
type pengerCell struct {
	Millions string
	Has      bool
}

type pengerRow struct {
	Year  string
	Cells []pengerCell
}

type pengerParty struct {
	ID    string
	Short string
	Name  string
}

type pengerLatest struct {
	ID                string
	Short             string
	Name              string
	Income            string
	IncomeBarClass    string
	StateSupport      string
	StateShare        string
	StateStackClass   string
	Contrib           string
	ContribShare      string
	ContribStackClass string
	OwnShare          string
	OwnStackClass     string
	Uncategorised     string
}

// RegisterRows is the register's published total per year, and RegisterLatest the
// per-party figure for the newest year it covers.
type pengerRegisterTotal struct {
	Year     string
	Millions string
	BarClass string
}

type pengerRegisterParty struct {
	ID       string
	Short    string
	Name     string
	Millions string
	BarClass string
}

type pengerCentralDonor struct {
	PartyID    string
	PartyShort string
	PartyName  string
	DonorName  string
	AmountKr   string
	BarClass   string
}

type pengerView struct {
	Meta            pageMeta
	SnapshotDate    string
	Parties         []pengerParty
	Rows            []pengerRow
	Latest          []pengerLatest
	LatestYear      string
	FirstYear       string
	TotalPartyYears int
	Table           string
	API             string
	HumanURL        string
	RetrievedAt     string
	Unit            string

	// The register block. Kept apart from the SSB figures above on the page as
	// well as in the data, because the two measure different things.
	RegisterTotals    []pengerRegisterTotal
	RegisterLatest    []pengerRegisterParty
	RegisterYear      string
	RegisterName      string
	RegisterURL       string
	RegisterRetrieved string
	RegisterNote      string

	DonorTop2025   []pengerCentralDonor
	DonorAll2025   []pengerCentralDonor
	DonorAll2024   []pengerCentralDonor
	DonorCount2025 int
	DonorCount2024 int

	SSBSubtypes []pengerSSBSubtypeRow

	LevelTotals2025 []pengerLevelTotalRow
	LevelSum2025    pengerLevelTotalRow
	LevelTotals2024 []pengerLevelTotalRow
	LevelSum2024    pengerLevelTotalRow

	MultiPartyCentralTop  []pengerMultiPartyRow
	MultiPartyCentralAll  []pengerMultiPartyRow
	MultiPartyCentralCnt  int
	MultiPartyAllLevel    []pengerMultiPartyRow
	MultiPartyAllLevelCnt int

	DonorHearingOverlaps []pengerDonorHearingRow
	InfluenceDisclaimer  string
}

type pengerSSBSubtypeRow struct {
	ID             string
	Short          string
	Name           string
	PrivatePersons string
	HasPrivate     bool
	Companies      string
	HasCompanies   bool
	WorkerOrgs     string
	HasWorkerOrgs  bool
	OtherOrgs      string
	HasOtherOrgs   bool
	Uncategorised  string
	HasUncat       bool
	Total          string
	HasTotal       bool
}

type pengerLevelTotalRow struct {
	ID                 string
	Short              string
	Name               string
	CentralKr          string
	RegionalLocalKr    string
	LocalSharePct      string
	AllLevelKr         string
	DonorCount         int
	CentralCount       int
	RegionalLocalCount int
}

type pengerMultiPartyParty struct {
	ID       string
	Short    string
	AmountKr string
}

type pengerMultiPartyRow struct {
	DonorName  string
	PartyCount int
	Parties    []pengerMultiPartyParty
	Years      string
	TotalKr    string
	BarClass   string
}

type pengerDonorHearingParty struct {
	ID               string
	Short            string
	AmountKr         string
	CentralKr        string
	RegionalLocalKr  string
	HasRegionalLocal bool
}

type pengerDonorHearingRow struct {
	OrgName          string
	DonorParties     []pengerDonorHearingParty
	TotalDonatedKr   string
	CentralDonatedKr string
	RegionalLocalKr  string
	IncludesLocal    bool
	OnlyLocal        bool
	DonorYears       string
	HearingCount     int
	WrittenCount     int
	OralCount        int
	Committees       string
}

// kronerMill formats kroner as millions with a Norwegian decimal comma, or "" for
// an absent figure. Absent is rendered as an empty cell, never as 0,00: a party
// that filed no accounts has no income figure, which is not the same as none.
func kronerMill(k *int64) string {
	if k == nil {
		return ""
	}
	s := strconv.FormatFloat(float64(*k)/1e6, 'f', 1, 64)
	return strings.Replace(s, ".", ",", 1)
}

// percent formats a derived share, or "" when the share has no denominator.
func percent(v float64) string {
	if v < 0 {
		return ""
	}
	s := strconv.FormatFloat(v, 'f', 1, 64)
	return strings.Replace(s, ".", ",", 1)
}

func selectFinanceParties(partyIDs, years []string, short, name map[string]string, hasFinance func(id, year string) bool) []pengerParty {
	var parties []pengerParty
	if len(years) == 0 {
		return parties
	}
	for _, id := range partyIDs {
		for _, y := range years {
			if hasFinance(id, y) {
				parties = append(parties, pengerParty{ID: id, Short: short[id], Name: name[id]})
				break
			}
		}
	}
	return parties
}

func buildPengerView(ds *data.Dataset, snapshotDate string) pengerView {
	short := map[string]string{}
	name := map[string]string{}
	for _, p := range ds.Parties {
		short[p.ID] = p.Short
		name[p.ID] = p.Name
	}

	// Party order follows the dataset's own party order, so the columns match the
	// rest of the site rather than SSB's numbering.
	years := data.FinanceYears()
	parties := selectFinanceParties(analysis.PartyIDs(ds), years, short, name, func(id, year string) bool {
		_, ok := data.FinanceFor(id, year)
		return ok
	})
	var rows []pengerRow
	for _, y := range years {
		row := pengerRow{Year: y}
		for _, p := range parties {
			f, ok := data.FinanceFor(p.ID, y)
			if !ok || f.StateSupport == nil {
				row.Cells = append(row.Cells, pengerCell{})
				continue
			}
			row.Cells = append(row.Cells, pengerCell{Millions: kronerMill(f.StateSupport), Has: true})
		}
		rows = append(rows, row)
	}

	var latest []pengerLatest
	latestYear := ""
	if len(years) > 0 {
		latestYear = years[len(years)-1]
	}
	var maxIncome int64
	for _, p := range parties {
		if f, ok := data.FinanceFor(p.ID, latestYear); ok && f.Income != nil && *f.Income > maxIncome {
			maxIncome = *f.Income
		}
	}
	for _, p := range parties {
		f, ok := data.FinanceFor(p.ID, latestYear)
		if !ok {
			continue
		}
		incBar := "pct-0"
		if maxIncome > 0 && f.Income != nil {
			incBar = pctStepClass(100 * float64(*f.Income) / float64(maxIncome))
		}
		sPct := f.StateShare()
		cPct := f.ContributionShare()
		oPct := 0.0
		if sPct >= 0 && cPct >= 0 {
			oPct = math.Max(0, 100.0-sPct-cPct)
		}
		// Round to 5% steps that sum to at most 100%
		sStep := int(math.Round(math.Max(0, sPct)/5.0)) * 5
		cStep := int(math.Round(math.Max(0, cPct)/5.0)) * 5
		if sStep+cStep > 100 {
			cStep = 100 - sStep
		}
		oStep := 100 - sStep - cStep
		latest = append(latest, pengerLatest{
			ID:                p.ID,
			Short:             p.Short,
			Name:              p.Name,
			Income:            kronerMill(f.Income),
			IncomeBarClass:    incBar,
			StateSupport:      kronerMill(f.StateSupport),
			StateShare:        percent(sPct),
			StateStackClass:   fmt.Sprintf("pct-%d", sStep),
			Contrib:           kronerMill(f.Contributions),
			ContribShare:      percent(cPct),
			ContribStackClass: fmt.Sprintf("pct-%d", cStep),
			OwnShare:          percent(oPct),
			OwnStackClass:     fmt.Sprintf("pct-%d", oStep),
			Uncategorised:     kronerMill(f.FromUncategorised),
		})
	}

	var maxRegTotal int64
	for _, r := range data.RegisterTotals() {
		if r.Amount > maxRegTotal {
			maxRegTotal = r.Amount
		}
	}
	var regTotals []pengerRegisterTotal
	for _, r := range data.RegisterTotals() {
		amount := r.Amount
		bar := "pct-0"
		if maxRegTotal > 0 {
			bar = pctStepClass(100 * float64(amount) / float64(maxRegTotal))
		}
		regTotals = append(regTotals, pengerRegisterTotal{
			Year:     r.Year,
			Millions: kronerMill(&amount),
			BarClass: bar,
		})
	}
	regYears := data.RegisterTotals()
	regYear := ""
	if len(regYears) > 0 {
		regYear = regYears[len(regYears)-1].Year
	}
	var maxRegParty int64
	for _, p := range parties {
		if amount, ok := data.RegisterFor(p.ID, regYear); ok && amount > maxRegParty {
			maxRegParty = amount
		}
	}
	var regLatest []pengerRegisterParty
	for _, p := range parties {
		if amount, ok := data.RegisterFor(p.ID, regYear); ok {
			v := amount
			bar := "pct-0"
			if maxRegParty > 0 {
				bar = pctStepClass(100 * float64(v) / float64(maxRegParty))
			}
			regLatest = append(regLatest, pengerRegisterParty{
				ID:       p.ID,
				Short:    p.Short,
				Name:     p.Name,
				Millions: kronerMill(&v),
				BarClass: bar,
			})
		}
	}
	regName, _, regURL, regRetrieved, regNote := data.RegisterSourceInfo()

	var maxDonor2025 int64
	for _, d := range data.RegisterCentralDonorsByYear("2025") {
		if d.Amount > maxDonor2025 {
			maxDonor2025 = d.Amount
		}
	}
	var maxDonor2024 int64
	for _, d := range data.RegisterCentralDonorsByYear("2024") {
		if d.Amount > maxDonor2024 {
			maxDonor2024 = d.Amount
		}
	}
	const topPerParty = 5
	var donorTop2025, donorAll2025, donorAll2024 []pengerCentralDonor
	for _, p := range parties {
		for idx, d := range data.RegisterCentralDonors(p.ID, "2025") {
			bar := "pct-0"
			if maxDonor2025 > 0 {
				bar = pctStepClass(100 * float64(d.Amount) / float64(maxDonor2025))
			}
			row := pengerCentralDonor{
				PartyID:    p.ID,
				PartyShort: p.Short,
				PartyName:  p.Name,
				DonorName:  d.ContributorName,
				AmountKr:   nok(d.Amount),
				BarClass:   bar,
			}
			donorAll2025 = append(donorAll2025, row)
			if idx < topPerParty {
				donorTop2025 = append(donorTop2025, row)
			}
		}
		for _, d := range data.RegisterCentralDonors(p.ID, "2024") {
			bar := "pct-0"
			if maxDonor2024 > 0 {
				bar = pctStepClass(100 * float64(d.Amount) / float64(maxDonor2024))
			}
			donorAll2024 = append(donorAll2024, pengerCentralDonor{
				PartyID:    p.ID,
				PartyShort: p.Short,
				PartyName:  p.Name,
				DonorName:  d.ContributorName,
				AmountKr:   nok(d.Amount),
				BarClass:   bar,
			})
		}
	}

	// 1. SSB 11233 contribution subtypes for latest year.
	var ssbSubtypes []pengerSSBSubtypeRow
	for _, p := range parties {
		sub, ok := data.SSBContributionSubtypes(p.ID, latestYear)
		if !ok {
			continue
		}
		row := pengerSSBSubtypeRow{
			ID:    p.ID,
			Short: p.Short,
			Name:  p.Name,
		}
		if sub.FromPrivatePersons != nil {
			row.PrivatePersons = nok(*sub.FromPrivatePersons)
			row.HasPrivate = true
		}
		if sub.FromCompanies != nil {
			row.Companies = nok(*sub.FromCompanies)
			row.HasCompanies = true
		}
		if sub.FromWorkerOrgs != nil {
			row.WorkerOrgs = nok(*sub.FromWorkerOrgs)
			row.HasWorkerOrgs = true
		}
		if sub.FromOtherOrgs != nil {
			row.OtherOrgs = nok(*sub.FromOtherOrgs)
			row.HasOtherOrgs = true
		}
		if sub.FromUncategorised != nil {
			row.Uncategorised = nok(*sub.FromUncategorised)
			row.HasUncat = true
		}
		if sub.ContributionsTotal != nil {
			row.Total = nok(*sub.ContributionsTotal)
			row.HasTotal = true
		}
		ssbSubtypes = append(ssbSubtypes, row)
	}

	// 2. Partiloven central vs regional/local/youth totals (2025 & 2024).
	partyByID := make(map[string]data.Party, len(ds.Parties))
	for _, p := range ds.Parties {
		partyByID[p.ID] = p
	}
	buildLevelRows := func(year string) ([]pengerLevelTotalRow, pengerLevelTotalRow) {
		raw := data.RegisterLevelTotals(year)
		rows := make([]pengerLevelTotalRow, 0, len(raw))
		var sumCentral, sumLocal, sumAll int64
		var sumCentralCnt, sumLocalCnt, sumDonorCnt int
		for _, lt := range raw {
			party := partyByID[lt.PartyID]
			sharePct := "0,0"
			if lt.AllLevelTotal > 0 {
				sharePct = percent(100 * float64(lt.RegionalLocalTotal) / float64(lt.AllLevelTotal))
			}
			rows = append(rows, pengerLevelTotalRow{
				ID:                 lt.PartyID,
				Short:              party.Short,
				Name:               party.Name,
				CentralKr:          nok(lt.CentralTotal),
				RegionalLocalKr:    nok(lt.RegionalLocalTotal),
				LocalSharePct:      sharePct,
				AllLevelKr:         nok(lt.AllLevelTotal),
				DonorCount:         lt.DonorCount,
				CentralCount:       lt.CentralCount,
				RegionalLocalCount: lt.RegionalLocalCount,
			})
			sumCentral += lt.CentralTotal
			sumLocal += lt.RegionalLocalTotal
			sumAll += lt.AllLevelTotal
			sumCentralCnt += lt.CentralCount
			sumLocalCnt += lt.RegionalLocalCount
			sumDonorCnt += lt.DonorCount
		}
		sumShare := "0,0"
		if sumAll > 0 {
			sumShare = percent(100 * float64(sumLocal) / float64(sumAll))
		}
		sumRow := pengerLevelTotalRow{
			Short:              "Sum (9 partier)",
			Name:               "Samlet for de ni stortingspartiene",
			CentralKr:          nok(sumCentral),
			RegionalLocalKr:    nok(sumLocal),
			LocalSharePct:      sumShare,
			AllLevelKr:         nok(sumAll),
			DonorCount:         sumDonorCnt,
			CentralCount:       sumCentralCnt,
			RegionalLocalCount: sumLocalCnt,
		}
		return rows, sumRow
	}
	level2025, levelSum2025 := buildLevelRows("2025")
	level2024, levelSum2024 := buildLevelRows("2024")

	// 3. Multi-party donors (2024–2025), central and all-level.
	buildMultiPartyRows := func(donors []data.MultiPartyDonor) []pengerMultiPartyRow {
		var maxTotal int64
		for _, d := range donors {
			if d.TotalAmount > maxTotal {
				maxTotal = d.TotalAmount
			}
		}
		out := make([]pengerMultiPartyRow, 0, len(donors))
		for _, d := range donors {
			type pa struct {
				id  string
				amt int64
			}
			var ps []pa
			for pid, amt := range d.PartyTotals {
				ps = append(ps, pa{id: pid, amt: amt})
			}
			sort.Slice(ps, func(i, j int) bool {
				if ps[i].amt != ps[j].amt {
					return ps[i].amt > ps[j].amt
				}
				return ps[i].id < ps[j].id
			})
			partyList := make([]pengerMultiPartyParty, 0, len(ps))
			for _, x := range ps {
				partyList = append(partyList, pengerMultiPartyParty{
					ID:       x.id,
					Short:    partyShortLabel(ds, x.id),
					AmountKr: nok(x.amt),
				})
			}
			bar := "pct-0"
			if maxTotal > 0 {
				bar = pctStepClass(100 * float64(d.TotalAmount) / float64(maxTotal))
			}
			out = append(out, pengerMultiPartyRow{
				DonorName:  d.DonorName,
				PartyCount: d.PartyCount,
				Parties:    partyList,
				Years:      strings.Join(d.Years, ", "),
				TotalKr:    nok(d.TotalAmount),
				BarClass:   bar,
			})
		}
		return out
	}
	multiCentralAll := buildMultiPartyRows(data.MultiPartyDonors([]string{"2024", "2025"}, false))
	const multiTopLimit = 15
	multiCentralTop := multiCentralAll
	if len(multiCentralTop) > multiTopLimit {
		multiCentralTop = multiCentralTop[:multiTopLimit]
	}
	multiAllLevel := buildMultiPartyRows(data.MultiPartyDonors([]string{"2024", "2025"}, true))

	// 4. Donor-hearing overlaps with central vs youth/local distinction.
	commNames := committeeNameMap()
	rawOverlaps := data.DonorHearingOverlaps()
	overlaps := make([]pengerDonorHearingRow, 0, len(rawOverlaps))
	for _, o := range rawOverlaps {
		dParties := make([]pengerDonorHearingParty, 0, len(o.DonorParties))
		for _, dp := range o.DonorParties {
			dParties = append(dParties, pengerDonorHearingParty{
				ID:               dp.PartyID,
				Short:            partyShortLabel(ds, dp.PartyID),
				AmountKr:         nok(dp.Amount),
				CentralKr:        nok(dp.CentralAmount),
				RegionalLocalKr:  nok(dp.RegionalLocalAmount),
				HasRegionalLocal: dp.RegionalLocalAmount > 0,
			})
		}
		commList := make([]string, 0, len(o.Committees))
		for _, cid := range o.Committees {
			if n, ok := commNames[cid]; ok && n != "" {
				commList = append(commList, n)
			} else {
				commList = append(commList, cid)
			}
		}
		regLocal := o.TotalDonated - o.CentralDonated
		overlaps = append(overlaps, pengerDonorHearingRow{
			OrgName:          o.OrgName,
			DonorParties:     dParties,
			TotalDonatedKr:   nok(o.TotalDonated),
			CentralDonatedKr: nok(o.CentralDonated),
			RegionalLocalKr:  nok(regLocal),
			IncludesLocal:    o.IncludesLocal,
			OnlyLocal:        o.CentralDonated == 0 && regLocal > 0,
			DonorYears:       strings.Join(o.DonorYears, ", "),
			HearingCount:     o.HearingCount,
			WrittenCount:     o.WrittenCount,
			OralCount:        o.OralCount,
			Committees:       strings.Join(commList, ", "),
		})
	}

	table, api, human, retrieved, unit := data.FinanceSource()
	firstYear := ""
	if len(years) > 0 {
		firstYear = years[0]
	}
	return pengerView{
		Meta: meta("Penger · hvem betaler for partiene",
			"Partifinansiering per parti og år, fra SSB tabell 11233: statlig støtte, bidrag og hvor stor del av inntekten de utgjør.",
			"/penger"),
		SnapshotDate:    snapshotDate,
		Parties:         parties,
		Rows:            rows,
		Latest:          latest,
		LatestYear:      latestYear,
		FirstYear:       firstYear,
		TotalPartyYears: len(data.PartyFinances()),
		Table:           table,
		API:             api,
		HumanURL:        human,
		RetrievedAt:     retrieved,
		Unit:            unit,

		RegisterTotals:    regTotals,
		RegisterLatest:    regLatest,
		RegisterYear:      regYear,
		RegisterName:      regName,
		RegisterURL:       regURL,
		RegisterRetrieved: regRetrieved,
		RegisterNote:      regNote,

		DonorTop2025:   donorTop2025,
		DonorAll2025:   donorAll2025,
		DonorAll2024:   donorAll2024,
		DonorCount2025: len(donorAll2025),
		DonorCount2024: len(donorAll2024),

		SSBSubtypes:           ssbSubtypes,
		LevelTotals2025:       level2025,
		LevelSum2025:          levelSum2025,
		LevelTotals2024:       level2024,
		LevelSum2024:          levelSum2024,
		MultiPartyCentralTop:  multiCentralTop,
		MultiPartyCentralAll:  multiCentralAll,
		MultiPartyCentralCnt:  len(multiCentralAll),
		MultiPartyAllLevel:    multiAllLevel,
		MultiPartyAllLevelCnt: len(multiAllLevel),
		DonorHearingOverlaps:  overlaps,
		InfluenceDisclaimer:   data.InfluenceDisclaimer,
	}
}
