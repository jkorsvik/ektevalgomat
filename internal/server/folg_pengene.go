package server

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jkorsvik/ektevalgomat/internal/analysis"
	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

// folgPengeneFinanceParty is one party's latest annual account summary for Step 1.
type folgPengeneFinanceParty struct {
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
	HasUncategorised  bool
}

// folgPengenePartyChip identifies a party in a vote/position split.
type folgPengenePartyChip struct {
	ID    string
	Short string
	Name  string
}

// folgPengeneReceiptRow is one row of the neutral 5-row transparency receipt table.
type folgPengeneReceiptRow struct {
	Item      string
	Status    string
	Source    string
	Href      string
	LinkLabel string
	BlindSpot bool
}

// folgPengeneVotePair is one empirical cross-block agreement pair from Stortinget roll calls.
type folgPengeneVotePair struct {
	AID          string
	AShort       string
	AName        string
	BID          string
	BShort       string
	BName        string
	Pct          int
	BarClass     string
	Agree        int
	AgreeText    string
	Compared     int
	ComparedText string
}

// folgPengeneBudgetAlt is one single-party 2027 budget alternative from Innst. 2 S.
type folgPengeneBudgetAlt struct {
	ID             string
	Short          string
	Name           string
	ChangeKr       int64
	Change         string
	SpendingChange string
	RevenueChange  string
	AmountMrd      string
	Class          string // "up", "down", or "flat"
}

type folgPengeneHearingOrg struct {
	Name         string
	Hearings     int
	OralCount    int
	WrittenCount int
	BarClass     string
}

// folgPengeneView is the precomputed, live-data-driven view model for /folg-pengene.
// Every figure is derived from the embedded datasets at startup so nothing can drift.
type folgPengeneView struct {
	Meta         pageMeta
	SnapshotDate string

	// Step 1 — Penger inn (/penger)
	FinanceYear      string
	FinanceFirstYear string
	FinanceTable     string
	FinanceRetrieved string
	FinanceTotalMill string
	FinanceStateMill string
	FinanceParties   []folgPengeneFinanceParty
	AnyUncategorised bool

	// Step 2 — Påvirkning og blindsonen (/personer + /utsagn/1)
	PeopleCount                string
	PeopleCountRaw             int
	RoleCount                  string
	CommitteeMemberships       string
	VoteTotal                  string
	VoteTotalRaw               int
	NamedVoteRows              string
	LobbyStatementNumber       int
	LobbyStatementText         string
	LobbyFor                   []folgPengenePartyChip
	LobbyMot                   []folgPengenePartyChip
	LobbyOther                 []folgPengenePartyChip
	ReceiptRows                []folgPengeneReceiptRow
	HearingSession             string
	HearingCount               string
	HearingCountRaw            int
	HearingCountText           string
	HearingWithOralCount       int
	HearingWithOralText        string
	HearingOralAppearances     string
	HearingOralAppearancesRaw  int
	HearingOralAppearancesText string
	HearingOralOrgCount        string
	HearingOralOrgCountRaw     int
	HearingOralOrgText         string
	HearingWithSubsCount       string
	HearingWithSubsCountRaw    int
	HearingWithSubsText        string
	HearingHTTP500Count        int
	HearingHTTP500Text         string
	HearingSubmissionCount     string
	HearingSubmissionCountRaw  int
	HearingSubmissionText      string
	HearingOrgCount            string
	HearingOrgCountRaw         int
	HearingOrgText             string
	HearingCombinedOrgCount    string
	HearingCombinedOrgCountRaw int
	HearingCombinedOrgText     string
	TopHearingOrgs             []folgPengeneHearingOrg

	// Step 3 — Ni partier, ikke to leire (/stemmer + /makt)
	PartyCount      int
	SeatTotal       int
	StortingSession string
	CrossBlockPairs []folgPengeneVotePair

	// Step 4 — Penger ut (/budsjett + /eierskap)
	BudgetYear           int
	BudgetSession        string
	BudgetInnstDoc       string
	BudgetDate           string
	BudgetVoteDate       string
	BudgetVoteFor        int
	BudgetVoteMot        int
	BudgetVoteAbsent     int
	BudgetSpendingMrd    string
	BudgetProp1sMrd      string
	BudgetVedtattMrd     string
	BudgetVedtattChange  string
	BudgetAreaCount      int
	BudgetPartiesFor     []string
	BudgetPartiesMot     []string
	BudgetPartiesForText string
	BudgetPartiesMotText string
	BudgetAlternatives   []folgPengeneBudgetAlt
	OwnershipCompanies   int
	OwnershipWhollyOwned int
	OwnershipEmployees   string
}

var norwegianMonths = [...]string{
	"", "januar", "februar", "mars", "april", "mai", "juni",
	"juli", "august", "september", "oktober", "november", "desember",
}

func norwegianLongDate(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	return fmt.Sprintf("%d. %s %d", t.Day(), norwegianMonths[t.Month()], t.Year())
}

// formatMillGrouped formats exact kroner as millions with one Norwegian comma
// decimal and non-breaking space grouping on the integer part (e.g. "1 018,0").
func formatMillGrouped(kr int64) string {
	neg := kr < 0
	abs := kr
	if neg {
		abs = -abs
	}
	tenthsTotal := (abs + 50_000) / 100_000
	if tenthsTotal == 0 {
		return "0,0"
	}
	whole := tenthsTotal / 10
	tenths := tenthsTotal % 10
	out := fmt.Sprintf("%s,%d", nok(whole), tenths)
	if neg {
		return "−" + out
	}
	return out
}

func buildFolgPengeneView(ds *data.Dataset, snapshotDate string) folgPengeneView {
	byID := make(map[string]data.Party, len(ds.Parties))
	partyIDs := make([]string, 0, len(ds.Parties))
	for _, p := range ds.Parties {
		byID[p.ID] = p
		partyIDs = append(partyIDs, p.ID)
	}

	// --- Step 1: Penger inn (SSB table 11233) ---
	years := data.FinanceYears()
	firstYear, latestYear := "", ""
	if len(years) > 0 {
		firstYear = years[0]
		latestYear = years[len(years)-1]
	}
	finTable, _, _, finRetrieved, _ := data.FinanceSource()

	var maxIncome int64
	var sumIncome int64
	var sumState int64
	for _, p := range ds.Parties {
		if f, ok := data.FinanceFor(p.ID, latestYear); ok {
			if f.Income != nil {
				sumIncome += *f.Income
				if *f.Income > maxIncome {
					maxIncome = *f.Income
				}
			}
			if f.StateSupport != nil {
				sumState += *f.StateSupport
			}
		}
	}

	finParties := make([]folgPengeneFinanceParty, 0, len(ds.Parties))
	anyUncat := false
	for _, p := range ds.Parties {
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
		sStep := int(math.Round(math.Max(0, sPct)/5.0)) * 5
		cStep := int(math.Round(math.Max(0, cPct)/5.0)) * 5
		if sStep+cStep > 100 {
			cStep = 100 - sStep
		}
		oStep := 100 - sStep - cStep

		uncat := kronerMill(f.FromUncategorised)
		hasUncat := f.FromUncategorised != nil && *f.FromUncategorised > 0
		if hasUncat {
			anyUncat = true
		}

		finParties = append(finParties, folgPengeneFinanceParty{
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
			Uncategorised:     uncat,
			HasUncategorised:  hasUncat,
		})
	}

	// --- Step 2: Påvirkning og blindsonen (/personer + /utsagn/1) ---
	peopleCount := len(data.People())
	roleCount := countRoles()
	ci := data.CommitteeSummary()
	pv := data.PersonVoteSummary()
	votes := data.Votes()
	voteTotal := len(votes)

	lobbyNum := 1
	lobbyText := ""
	if st, ok := ds.Statement("utsagn-01"); ok {
		lobbyNum = st.Number
		lobbyText = st.Text
	}
	var lobbyFor, lobbyMot, lobbyOther []folgPengenePartyChip
	for _, p := range ds.Parties {
		cell := scoring.ComputeCell(ds, "utsagn-01", p.ID)
		chip := folgPengenePartyChip{ID: p.ID, Short: p.Short, Name: p.Name}
		if cell.PartyPosition == nil {
			lobbyOther = append(lobbyOther, chip)
			continue
		}
		switch {
		case *cell.PartyPosition > 0:
			lobbyFor = append(lobbyFor, chip)
		case *cell.PartyPosition < 0:
			lobbyMot = append(lobbyMot, chip)
		default:
			lobbyOther = append(lobbyOther, chip)
		}
	}

	budgetFrames := data.BudgetFrames2027Data()

	receiptRows := []folgPengeneReceiptRow{
		{
			Item:      "Partiregnskap og større pengegaver",
			Status:    "Offentlig",
			Source:    fmt.Sprintf("SSB tabell %s (%s–%s) og Partiregisteret", finTable, firstYear, latestYear),
			Href:      "/penger",
			LinkLabel: "Åpne /penger",
		},
		{
			Item:      "Styreverv, aksjer og komitéplasser",
			Status:    "Offentlig",
			Source:    fmt.Sprintf("%s representanter, %s daterte roller og %s komitéplasser", thousands(peopleCount), thousands(roleCount), thousands(ci.Counts["memberships"])),
			Href:      "/personer",
			LinkLabel: "Åpne /personer",
		},
		{
			Item:      "Voteringer i stortingssalen",
			Status:    "Offentlig",
			Source:    fmt.Sprintf("%s voteringer fra Stortingets åpne data", thousands(voteTotal)),
			Href:      "/stemmer",
			LinkLabel: "Åpne /stemmer",
		},
		{
			Item:      "Statsbudsjettet og partienes alternativer",
			Status:    "Offentlig",
			Source:    fmt.Sprintf("Prop. 1 S og %s (%d rammeområder)", budgetFrames.Sources.Innst2S.Document, len(budgetFrames.Areas)),
			Href:      "/budsjett",
			LinkLabel: "Åpne /budsjett",
		},
		{
			Item:      "Hvem som betaler for å påvirke statsråder og stortingskomiteer (lobbying)",
			Status:    "Ingen offentlig logg i Norge",
			Source:    fmt.Sprintf("Ikke lovpålagt i Norge. Se hvordan de %d partiene stemte på utsagn %d.", len(ds.Parties), lobbyNum),
			Href:      fmt.Sprintf("/utsagn/%d", lobbyNum),
			LinkLabel: fmt.Sprintf("Se utsagn %d", lobbyNum),
			BlindSpot: true,
		},
	}

	// --- Step 3: Ni partier, ikke to leire (/stemmer + /makt) ---
	allPairs := analysis.VoteAgreement(votes, partyIDs, 100)
	pairLookup := make(map[string]analysis.Pair, len(allPairs)*2)
	for _, pair := range allPairs {
		pairLookup[pair.A+"|"+pair.B] = pair
		pairLookup[pair.B+"|"+pair.A] = analysis.Pair{
			A:        pair.B,
			B:        pair.A,
			Compared: pair.Compared,
			Agree:    pair.Agree,
		}
	}

	selectedPairs := [][2]string{
		{"ap", "h"},
		{"ap", "frp"},
		{"sp", "frp"},
		{"v", "sv"},
		{"h", "mdg"},
	}
	crossBlockPairs := make([]folgPengeneVotePair, 0, len(selectedPairs))
	for _, sp := range selectedPairs {
		pair, ok := pairLookup[sp[0]+"|"+sp[1]]
		if !ok || pair.Compared < 100 {
			continue
		}
		pa, pb := byID[sp[0]], byID[sp[1]]
		pctVal := int(math.Round(pair.Pct()))
		crossBlockPairs = append(crossBlockPairs, folgPengeneVotePair{
			AID:          pa.ID,
			AShort:       pa.Short,
			AName:        pa.Name,
			BID:          pb.ID,
			BShort:       pb.Short,
			BName:        pb.Name,
			Pct:          pctVal,
			BarClass:     pctStepClass(pair.Pct()),
			Agree:        pair.Agree,
			AgreeText:    thousands(pair.Agree),
			Compared:     pair.Compared,
			ComparedText: thousands(pair.Compared),
		})
	}

	// --- Step 4: Penger ut (/budsjett + /eierskap) ---
	var partiesFor, partiesMot []string
	for _, vp := range budgetFrames.Vote.Parties {
		lbl := partyShortLabel(ds, vp.Party)
		if vp.For > 0 {
			partiesFor = append(partiesFor, lbl)
		}
		if vp.Mot > 0 {
			partiesMot = append(partiesMot, lbl)
		}
	}

	budgetSpendingMrd := ""
	if b2027, ok := ds.Budget("budsjett-2027"); ok {
		for _, kf := range b2027.KeyFigures {
			if kf.Label == "Sum av utgiftskapitlene" {
				budgetSpendingMrd = kf.Value
				if strings.HasSuffix(budgetSpendingMrd, " mrd") {
					budgetSpendingMrd += ". kr"
				}
				break
			}
		}
	}

	altOrder := []string{"frp", "h", "krf", "v", "sv", "mdg"}
	budgetAlts := make([]folgPengeneBudgetAlt, 0, len(altOrder))
	for _, key := range altOrder {
		val, ok := budgetFrames.Totals.Values[key]
		if !ok {
			continue
		}
		p := byID[key]
		chg := formatMrdRounded(val.ChangeKr)
		spendKr, revKr := budget2027AreaSplit(budgetFrames, key)
		budgetAlts = append(budgetAlts, folgPengeneBudgetAlt{
			ID:             key,
			Short:          partyShortLabel(ds, key),
			Name:           p.Name,
			ChangeKr:       val.ChangeKr,
			Change:         chg,
			SpendingChange: formatMrdRounded(spendKr),
			RevenueChange:  formatMrdRounded(revKr),
			AmountMrd:      formatMrdAmountRounded(val.AmountKr),
			Class:          rammerCellClass(val.ChangeKr, chg),
		})
	}

	own := data.SummariseOwnership()

	hs := data.HearingsSummary()
	topOrgs := data.TopHearingOrganisationsWithMode("all", 10)
	maxHearings := 0
	for _, o := range topOrgs {
		if o.HearingCount > maxHearings {
			maxHearings = o.HearingCount
		}
	}
	hearingOrgs := make([]folgPengeneHearingOrg, 0, len(topOrgs))
	for _, o := range topOrgs {
		bar := "pct-0"
		if maxHearings > 0 {
			bar = pctStepClass(100 * float64(o.HearingCount) / float64(maxHearings))
		}
		hearingOrgs = append(hearingOrgs, folgPengeneHearingOrg{
			Name:         o.Organisation,
			Hearings:     o.HearingCount,
			OralCount:    o.OralCount,
			WrittenCount: o.WrittenCount,
			BarClass:     bar,
		})
	}

	return withFolgPengeneInflections(folgPengeneView{
		Meta: meta(
			"Følg pengene · makt, åpenhet og ni partier · Ekte valgomat",
			"Følg pengene i norsk politikk: partifinansiering, verv og blindsone for lobbyvirksomhet, stemmemønster på tvers av blokker og statsbudsjettet for 2027.",
			"/folg-pengene",
		),
		SnapshotDate: snapshotDate,

		FinanceYear:      latestYear,
		FinanceFirstYear: firstYear,
		FinanceTable:     finTable,
		FinanceRetrieved: finRetrieved,
		FinanceTotalMill: formatMillGrouped(sumIncome),
		FinanceStateMill: formatMillGrouped(sumState),
		FinanceParties:   finParties,
		AnyUncategorised: anyUncat,

		PeopleCount:                thousands(peopleCount),
		PeopleCountRaw:             peopleCount,
		RoleCount:                  thousands(roleCount),
		CommitteeMemberships:       thousands(ci.Counts["memberships"]),
		VoteTotal:                  thousands(voteTotal),
		VoteTotalRaw:               voteTotal,
		NamedVoteRows:              thousands(pv.RepresentativeRows),
		LobbyStatementNumber:       lobbyNum,
		LobbyStatementText:         lobbyText,
		LobbyFor:                   lobbyFor,
		LobbyMot:                   lobbyMot,
		LobbyOther:                 lobbyOther,
		ReceiptRows:                receiptRows,
		HearingSession:             hs.Session,
		HearingCount:               thousands(hs.Hearings),
		HearingCountRaw:            hs.Hearings,
		HearingWithOralCount:       hs.OralHearings,
		HearingOralAppearances:     thousands(hs.OralAppearances),
		HearingOralAppearancesRaw:  hs.OralAppearances,
		HearingOralOrgCount:        thousands(hs.OralOrgs),
		HearingOralOrgCountRaw:     hs.OralOrgs,
		HearingWithSubsCount:       thousands(hs.HearingsWithWritten),
		HearingWithSubsCountRaw:    hs.HearingsWithWritten,
		HearingHTTP500Count:        hs.HearingsHTTP500NoData,
		HearingSubmissionCount:     thousands(hs.Submissions),
		HearingSubmissionCountRaw:  hs.Submissions,
		HearingOrgCount:            thousands(hs.WrittenOrgs),
		HearingOrgCountRaw:         hs.WrittenOrgs,
		HearingCombinedOrgCount:    thousands(hs.CombinedOrgs),
		HearingCombinedOrgCountRaw: hs.CombinedOrgs,
		TopHearingOrgs:             hearingOrgs,

		PartyCount:      len(ds.Parties),
		SeatTotal:       data.SeatTotal(),
		StortingSession: data.StortingSession(),
		CrossBlockPairs: crossBlockPairs,

		BudgetYear:           budgetFrames.Year,
		BudgetSession:        budgetFrames.Session,
		BudgetInnstDoc:       budgetFrames.Sources.Innst2S.Document,
		BudgetDate:           budgetFrames.Vote.Date,
		BudgetVoteDate:       norwegianLongDate(budgetFrames.Vote.Date),
		BudgetVoteFor:        budgetFrames.Vote.For,
		BudgetVoteMot:        budgetFrames.Vote.Mot,
		BudgetVoteAbsent:     budgetFrames.Vote.IkkeTilstede,
		BudgetSpendingMrd:    budgetSpendingMrd,
		BudgetProp1sMrd:      formatMrdAmountRounded(budgetFrames.Totals.Prop1sKr),
		BudgetVedtattMrd:     formatMrdAmountRounded(budgetFrames.Totals.Values["vedtatt"].AmountKr),
		BudgetVedtattChange:  formatMrdRounded(budgetFrames.Totals.Values["vedtatt"].ChangeKr),
		BudgetAreaCount:      len(budgetFrames.Areas),
		BudgetPartiesFor:     partiesFor,
		BudgetPartiesMot:     partiesMot,
		BudgetPartiesForText: strings.Join(partiesFor, ", "),
		BudgetPartiesMotText: strings.Join(partiesMot, ", "),
		BudgetAlternatives:   budgetAlts,
		OwnershipCompanies:   own.Companies,
		OwnershipWhollyOwned: own.WhollyOwned,
		OwnershipEmployees:   thousands(own.Employees),
	})
}

func withFolgPengeneInflections(v folgPengeneView) folgPengeneView {
	v.HearingCountText = pluralNO(v.HearingCountRaw, "høring", "høringer")
	v.HearingWithOralText = pluralNO(v.HearingWithOralCount, "høring", "høringer")
	v.HearingOralAppearancesText = pluralNO(v.HearingOralAppearancesRaw, "muntlig høringsopptreden", "muntlige høringsopptredener")
	v.HearingOralOrgText = pluralNO(v.HearingOralOrgCountRaw, "ulik organisasjon", "ulike organisasjoner")
	v.HearingWithSubsText = pluralNO(v.HearingWithSubsCountRaw, "høring", "høringer")
	v.HearingHTTP500Text = pluralNO(v.HearingHTTP500Count, "høring", "høringer")
	v.HearingSubmissionText = pluralNO(v.HearingSubmissionCountRaw, "skriftlig innspill", "skriftlige innspill")
	v.HearingOrgText = pluralNO(v.HearingOrgCountRaw, "ulik organisasjon", "ulike organisasjoner")
	v.HearingCombinedOrgText = pluralNO(v.HearingCombinedOrgCountRaw, "samlet ulik organisasjon", "samlet ulike organisasjoner")
	return v
}
