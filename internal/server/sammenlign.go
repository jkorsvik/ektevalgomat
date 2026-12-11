package server

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/analysis"
	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

// defaultComparePartner returns a deterministic, distinct cross-spectrum
// comparison partner for partyID so neither /parti/{id} nor /sammenlign ever
// pairs a party with itself.
func defaultComparePartner(partyID string) string {
	if partyID == "h" {
		return "ap"
	}
	return "h"
}

// partyMoneyReceipt carries one party's latest SSB table 11233 annual accounts
// and Partiregisteret summary, shared between /sammenlign and /parti/{id}.
type partyMoneyReceipt struct {
	HasData           bool
	Year              string
	FirstYear         string
	Table             string
	Retrieved         string
	IncomeMill        string
	StateSupportMill  string
	StateShare        string
	StateStackClass   string
	ContribMill       string
	ContribShare      string
	ContribStackClass string
	OwnShare          string
	OwnStackClass     string
	HasUncategorised  bool
	UncategorisedMill string
	HasRegister       bool
	RegisterYear      string
	RegisterMill      string
}

// partyBudget2027Receipt carries one party's 2027 budget frame summary derived
// from the exact rammer2027.go helpers (expenditure areas 1–20, tax/revenue
// areas 21–22, net deviation from Prop. 1 S, and net rammesum).
type partyBudget2027Receipt struct {
	Year              int
	InnstDoc          string
	VoteDate          string
	VoteDateHuman     string
	HasOwnAlternative bool
	BasisLabel        string
	VoteStance        string
	SpendingChange    string
	RevenueChange     string
	NetChange         string
	NetChangeClass    string
	NetAmount         string
	Prop1sAmount      string
}

// partyTransparencyItem holds one party's documented stance on one of the five
// democratic-transparency statements (utsagn-01..05).
type partyTransparencyItem struct {
	Number        int
	ID            string
	ShortName     string
	Text          string
	HasPosition   bool
	PositionValue int
	PositionWord  string
	PositionLabel string
	Href          string
}

// partyPeopleReceipt holds one party's current Storting seats and registered
// verv/selskapsinteresser counts, matching /personer and /makt 100%.
type partyPeopleReceipt struct {
	Seats                int
	PeopleCount          int
	VervCount            int
	InterestCount        int
	VervAndInterestTotal int
	WithVerv             int
	WithVervOrInterest   int
	RoleTotal            int
	RegisterDate         string
	Session              string
	SeatsText            string
	VervText             string
	InterestText         string
}

// partyFourReceipts bundles all four verifiable public-source receipts for one
// party so /parti/{id} and /sammenlign share a single source of truth.
type partyFourReceipts struct {
	Party               data.Party
	Money               partyMoneyReceipt
	Budget              partyBudget2027Receipt
	Transparency        []partyTransparencyItem
	TransparencySummary string
	People              partyPeopleReceipt
	ComparePartnerID    string
	ComparePartnerShort string
}

func buildPartyMoneyReceipt(partyID string) partyMoneyReceipt {
	years := data.FinanceYears()
	firstYear, latestYear := "", ""
	if len(years) > 0 {
		firstYear = years[0]
		latestYear = years[len(years)-1]
	}
	table, _, _, retrieved, _ := data.FinanceSource()
	rec := partyMoneyReceipt{
		Year:      latestYear,
		FirstYear: firstYear,
		Table:     table,
		Retrieved: retrieved,
	}

	if latestYear != "" {
		if f, ok := data.FinanceFor(partyID, latestYear); ok {
			rec.HasData = true
			rec.IncomeMill = kronerMill(f.Income)
			rec.StateSupportMill = kronerMill(f.StateSupport)
			rec.ContribMill = kronerMill(f.Contributions)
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

			rec.StateShare = percent(sPct)
			rec.StateStackClass = fmt.Sprintf("pct-%d", sStep)
			rec.ContribShare = percent(cPct)
			rec.ContribStackClass = fmt.Sprintf("pct-%d", cStep)
			rec.OwnShare = percent(oPct)
			rec.OwnStackClass = fmt.Sprintf("pct-%d", oStep)
			if f.FromUncategorised != nil && *f.FromUncategorised > 0 {
				rec.HasUncategorised = true
				rec.UncategorisedMill = kronerMill(f.FromUncategorised)
			}
		}
	}

	regTotals := data.RegisterTotals()
	if len(regTotals) > 0 {
		regYear := regTotals[len(regTotals)-1].Year
		if amount, ok := data.RegisterFor(partyID, regYear); ok {
			v := amount
			rec.HasRegister = true
			rec.RegisterYear = regYear
			rec.RegisterMill = kronerMill(&v)
		}
	}
	return rec
}

func buildPartyBudget2027Receipt(partyID string) partyBudget2027Receipt {
	frames := data.BudgetFrames2027Data()
	votedFor := false
	votedMot := false
	for _, vp := range frames.Vote.Parties {
		if vp.Party == partyID {
			if vp.For > 0 {
				votedFor = true
			}
			if vp.Mot > 0 {
				votedMot = true
			}
			break
		}
	}

	voteStance := ""
	switch {
	case votedFor && !votedMot:
		voteStance = "Stemte for rammevedtaket"
	case votedMot && !votedFor:
		voteStance = "Stemte mot rammevedtaket"
	case votedFor && votedMot:
		voteStance = "Delt i voteringen om rammevedtaket"
	}

	hasOwn := false
	for _, col := range frames.Columns {
		if col.Kind == "party" && col.Party == partyID {
			if _, ok := frames.Totals.Values[partyID]; ok {
				hasOwn = true
			}
			break
		}
	}

	colKey := "vedtatt"
	basisLabel := "Vedtatt rammevedtak 7. des. 2026 (uten eget enkeltpartibudsjett i tabell 3.2)"
	if hasOwn {
		colKey = partyID
		basisLabel = "Eget alternativ i " + frames.Sources.Innst2S.Document
	} else if partyID == "ap" {
		basisLabel = "Regjeringens forslag (Prop. 1 S) · stemte for vedtatt rammevedtak"
	}

	spendKr, revKr := budget2027AreaSplit(frames, colKey)
	totVal := frames.Totals.Values[colKey]
	netChg := formatMrdRounded(totVal.ChangeKr)

	return partyBudget2027Receipt{
		Year:              frames.Year,
		InnstDoc:          frames.Sources.Innst2S.Document,
		VoteDate:          frames.Vote.Date,
		VoteDateHuman:     norwegianLongDate(frames.Vote.Date),
		HasOwnAlternative: hasOwn,
		BasisLabel:        basisLabel,
		VoteStance:        voteStance,
		SpendingChange:    formatMrdRounded(spendKr),
		RevenueChange:     formatMrdRounded(revKr),
		NetChange:         netChg,
		NetChangeClass:    rammerCellClass(totVal.ChangeKr, netChg),
		NetAmount:         formatMrdAmountRounded(totVal.AmountKr),
		Prop1sAmount:      formatMrdAmountRounded(frames.Totals.Prop1sKr),
	}
}

func buildPartyTransparency(ds *data.Dataset, partyID string) ([]partyTransparencyItem, string) {
	items := make([]partyTransparencyItem, 0, 5)
	forCount, motCount, neutralCount, unratedCount := 0, 0, 0, 0

	for n := 1; n <= 5; n++ {
		id := fmt.Sprintf("utsagn-%02d", n)
		st, ok := ds.Statement(id)
		if !ok {
			continue
		}
		cell := scoring.ComputeCell(ds, st.ID, partyID)
		item := partyTransparencyItem{
			Number:       st.Number,
			ID:           st.ID,
			ShortName:    st.ShortName,
			Text:         st.Text,
			PositionWord: "Ikke vurdert",
			Href:         fmt.Sprintf("/utsagn/%d", st.Number),
		}
		if cell.PartyPosition != nil {
			v := *cell.PartyPosition
			item.HasPosition = true
			item.PositionValue = v
			item.PositionWord = scoring.PositionWord(cell.PartyPosition)
			item.PositionLabel = scoring.PositionLabel(cell.PartyPosition)
			switch {
			case v > 0:
				forCount++
			case v < 0:
				motCount++
			default:
				neutralCount++
			}
		} else {
			unratedCount++
		}
		items = append(items, item)
	}

	var parts []string
	if forCount > 0 {
		parts = append(parts, fmt.Sprintf("%d for", forCount))
	}
	if motCount > 0 {
		parts = append(parts, fmt.Sprintf("%d mot", motCount))
	}
	if neutralCount > 0 {
		parts = append(parts, fmt.Sprintf("%d delt/nøytral", neutralCount))
	}
	if unratedCount > 0 {
		parts = append(parts, fmt.Sprintf("%d ikke vurdert", unratedCount))
	}
	return items, strings.Join(parts, ", ")
}

func buildPartyPeopleReceipt(partyID string) partyPeopleReceipt {
	seats := data.SeatCounts()[partyID]
	peopleCount, vervCount, interestCount, withVerv, withVervOrInterest, roleTotal := 0, 0, 0, 0, 0, 0

	for _, p := range data.People() {
		if p.PartyID != partyID {
			continue
		}
		peopleCount++
		hasVerv := false
		hasInterest := false
		for _, r := range p.Roles {
			roleTotal++
			if r.Role == "verv" {
				vervCount++
				hasVerv = true
			}
			if r.Role == "selskapsinteresse" {
				interestCount++
				hasInterest = true
			}
		}
		if hasVerv {
			withVerv++
		}
		if hasVerv || hasInterest {
			withVervOrInterest++
		}
	}
	if seats == 0 {
		seats = peopleCount
	}

	return partyPeopleReceipt{
		Seats:                seats,
		PeopleCount:          peopleCount,
		VervCount:            vervCount,
		InterestCount:        interestCount,
		VervAndInterestTotal: vervCount + interestCount,
		WithVerv:             withVerv,
		WithVervOrInterest:   withVervOrInterest,
		RoleTotal:            roleTotal,
		RegisterDate:         data.VervSnapshotDate(),
		Session:              data.StortingSession(),
		SeatsText:            pluralNO(seats, "representant", "representanter"),
		VervText:             pluralNO(vervCount, "verv", "verv"),
		InterestText:         pluralNO(interestCount, "selskapsinteresse", "selskapsinteresser"),
	}
}

func buildPartyFourReceipts(ds *data.Dataset, party data.Party) partyFourReceipts {
	transp, summary := buildPartyTransparency(ds, party.ID)
	partnerID := defaultComparePartner(party.ID)
	partnerShort := partyShortLabel(ds, partnerID)
	return partyFourReceipts{
		Party:               party,
		Money:               buildPartyMoneyReceipt(party.ID),
		Budget:              buildPartyBudget2027Receipt(party.ID),
		Transparency:        transp,
		TransparencySummary: summary,
		People:              buildPartyPeopleReceipt(party.ID),
		ComparePartnerID:    partnerID,
		ComparePartnerShort: partnerShort,
	}
}

// --- /sammenlign view model ---

type sammenlignPartyOption struct {
	ID        string
	Short     string
	Name      string
	SelectedA bool
	SelectedB bool
}

type sammenlignQuickPair struct {
	AID    string
	BID    string
	Label  string
	Href   string
	Active bool
}

type sammenlignStatementRow struct {
	Number     int
	ID         string
	ShortName  string
	Dimension  string
	Href       string
	PosAWord   string
	PosALabel  string
	PosBWord   string
	PosBLabel  string
	Gap        int
	Opposite   bool
	ExactMatch bool
}

type sammenlignTransparencyRow struct {
	Number   int
	ID       string
	Short    string
	Href     string
	HasPosA  bool
	PosAWord string
	PosALbl  string
	HasPosB  bool
	PosBWord string
	PosBLbl  string
	SameSide bool
}

type sammenlignView struct {
	Meta             pageMeta
	SnapshotDate     string
	PartyA           data.Party
	PartyB           data.Party
	ReceiptsA        partyFourReceipts
	ReceiptsB        partyFourReceipts
	Notice           string
	PartyOptions     []sammenlignPartyOption
	QuickPairs       []sammenlignQuickPair
	VoteAgreement    matrixCell
	VoteAgreeText    string
	VoteComparedText string
	VoteTotalText    string
	StatementTotal   int
	BothCodedCount   int
	UncomparedCount  int
	AgreeCount       int
	DisagreeCount    int
	PartialCount     int
	DisagreeRows     []sammenlignStatementRow
	PartialRows      []sammenlignStatementRow
	AgreeRows        []sammenlignStatementRow
	TransparencyRows []sammenlignTransparencyRow
}

var sammenlignQuickPairDefs = []struct {
	a     string
	b     string
	label string
}{
	{"ap", "h", "Ap mot H"},
	{"frp", "sv", "FrP mot SV"},
	{"sp", "v", "Sp mot V"},
	{"mdg", "rodt", "MDG mot R"},
	{"h", "frp", "H mot FrP"},
	{"ap", "sp", "Ap mot Sp"},
}

func resolveSammenlignPair(ds *data.Dataset, rawA, rawB string) (data.Party, data.Party, string) {
	aID := strings.ToLower(strings.TrimSpace(rawA))
	bID := strings.ToLower(strings.TrimSpace(rawB))
	pa, okA := ds.Party(aID)
	pb, okB := ds.Party(bID)

	lookupOrFallback := func(id, exclude string) data.Party {
		if p, ok := ds.Party(id); ok && p.ID != exclude {
			return p
		}
		for _, p := range ds.Parties {
			if p.ID != exclude {
				return p
			}
		}
		if len(ds.Parties) > 0 {
			return ds.Parties[0]
		}
		return data.Party{}
	}

	switch {
	case okA && okB && pa.ID != pb.ID:
		return pa, pb, ""
	case okA && okB && pa.ID == pb.ID:
		partner := lookupOrFallback(defaultComparePartner(pa.ID), pa.ID)
		notice := fmt.Sprintf("Du valgte %s to ganger. Siden viser %s mot %s i stedet — velg et annet parti i menyen over for å bytte.",
			pa.Name, pa.Name, partner.Name)
		return pa, partner, notice
	case okA && !okB:
		return pa, lookupOrFallback(defaultComparePartner(pa.ID), pa.ID), ""
	case !okA && okB:
		defA := "ap"
		if pb.ID == "ap" {
			defA = "h"
		}
		return lookupOrFallback(defA, pb.ID), pb, ""
	default:
		first := lookupOrFallback("ap", "")
		second := lookupOrFallback("h", first.ID)
		return first, second, ""
	}
}

func buildSammenlignView(ds *data.Dataset, votes []data.Vote, query url.Values, snapshotDate string) sammenlignView {
	partyA, partyB, notice := resolveSammenlignPair(ds, query.Get("a"), query.Get("b"))

	options := make([]sammenlignPartyOption, 0, len(ds.Parties))
	for _, p := range ds.Parties {
		options = append(options, sammenlignPartyOption{
			ID:        p.ID,
			Short:     p.Short,
			Name:      p.Name,
			SelectedA: p.ID == partyA.ID,
			SelectedB: p.ID == partyB.ID,
		})
	}

	quickPairs := make([]sammenlignQuickPair, 0, len(sammenlignQuickPairDefs))
	for _, qp := range sammenlignQuickPairDefs {
		active := (partyA.ID == qp.a && partyB.ID == qp.b) || (partyA.ID == qp.b && partyB.ID == qp.a)
		quickPairs = append(quickPairs, sammenlignQuickPair{
			AID:    qp.a,
			BID:    qp.b,
			Label:  qp.label,
			Href:   fmt.Sprintf("/sammenlign?a=%s&b=%s", qp.a, qp.b),
			Active: active,
		})
	}

	// Section 1a: Pairwise roll-call voting agreement using the exact same
	// formula and rounding as stemmer.go so numbers are 100% consistent.
	var voteCell matrixCell
	pairs := analysis.VoteAgreement(votes, []string{partyA.ID, partyB.ID}, 1)
	if len(pairs) > 0 {
		p := pairs[0]
		pctVal := int(p.Pct() + 0.5)
		heat := ""
		if p.Compared > 0 && pctVal >= 70 {
			heat = "heat-hi"
		}
		voteCell = matrixCell{
			A:         partyA.ID,
			B:         partyB.ID,
			AShort:    partyA.Short,
			BShort:    partyB.Short,
			Pct:       pctVal,
			BarClass:  pctStepClass(float64(pctVal)),
			HeatClass: heat,
			Compared:  p.Compared,
			Agree:     p.Agree,
			HasData:   p.Compared > 0,
		}
	}

	// Section 1b: Statement-by-statement comparison across all ds.Statements.
	var disagreeRows, partialRows, agreeRows []sammenlignStatementRow
	uncompared := 0
	for _, st := range ds.Statements {
		cA := scoring.ComputeCell(ds, st.ID, partyA.ID)
		cB := scoring.ComputeCell(ds, st.ID, partyB.ID)
		if cA.PartyPosition == nil || cB.PartyPosition == nil {
			uncompared++
			continue
		}
		vA, vB := *cA.PartyPosition, *cB.PartyPosition
		gap := vA - vB
		if gap < 0 {
			gap = -gap
		}
		opposite := (vA > 0 && vB < 0) || (vA < 0 && vB > 0)
		exact := vA == vB

		row := sammenlignStatementRow{
			Number:     st.Number,
			ID:         st.ID,
			ShortName:  st.ShortName,
			Dimension:  st.Dimension,
			Href:       fmt.Sprintf("/utsagn/%d", st.Number),
			PosAWord:   scoring.PositionWord(cA.PartyPosition),
			PosALabel:  scoring.PositionLabel(cA.PartyPosition),
			PosBWord:   scoring.PositionWord(cB.PartyPosition),
			PosBLabel:  scoring.PositionLabel(cB.PartyPosition),
			Gap:        gap,
			Opposite:   opposite,
			ExactMatch: exact,
		}
		switch {
		case exact:
			agreeRows = append(agreeRows, row)
		case opposite:
			disagreeRows = append(disagreeRows, row)
		default:
			partialRows = append(partialRows, row)
		}
	}
	sort.SliceStable(disagreeRows, func(i, j int) bool {
		if disagreeRows[i].Gap != disagreeRows[j].Gap {
			return disagreeRows[i].Gap > disagreeRows[j].Gap
		}
		return disagreeRows[i].Number < disagreeRows[j].Number
	})
	sort.SliceStable(partialRows, func(i, j int) bool {
		if partialRows[i].Gap != partialRows[j].Gap {
			return partialRows[i].Gap > partialRows[j].Gap
		}
		return partialRows[i].Number < partialRows[j].Number
	})
	sort.SliceStable(agreeRows, func(i, j int) bool {
		return agreeRows[i].Number < agreeRows[j].Number
	})

	receiptsA := buildPartyFourReceipts(ds, partyA)
	receiptsB := buildPartyFourReceipts(ds, partyB)

	transpRows := make([]sammenlignTransparencyRow, 0, len(receiptsA.Transparency))
	for i := range receiptsA.Transparency {
		itemA := receiptsA.Transparency[i]
		var itemB partyTransparencyItem
		if i < len(receiptsB.Transparency) {
			itemB = receiptsB.Transparency[i]
		}
		sameSide := itemA.HasPosition && itemB.HasPosition &&
			((itemA.PositionValue > 0 && itemB.PositionValue > 0) ||
				(itemA.PositionValue < 0 && itemB.PositionValue < 0) ||
				(itemA.PositionValue == 0 && itemB.PositionValue == 0))
		transpRows = append(transpRows, sammenlignTransparencyRow{
			Number:   itemA.Number,
			ID:       itemA.ID,
			Short:    itemA.ShortName,
			Href:     itemA.Href,
			HasPosA:  itemA.HasPosition,
			PosAWord: itemA.PositionWord,
			PosALbl:  itemA.PositionLabel,
			HasPosB:  itemB.HasPosition,
			PosBWord: itemB.PositionWord,
			PosBLbl:  itemB.PositionLabel,
			SameSide: sameSide,
		})
	}

	return sammenlignView{
		Meta: meta("Sammenlign partier · to partier side om side · Ekte valgomat",
			"Sammenlign to valgfrie stortingspartier side om side på voteringer, kodede utsagn, partipenger fra SSB, statsbudsjettet for 2027 og åpenhet.",
			"/sammenlign"),
		SnapshotDate:     snapshotDate,
		PartyA:           partyA,
		PartyB:           partyB,
		ReceiptsA:        receiptsA,
		ReceiptsB:        receiptsB,
		Notice:           notice,
		PartyOptions:     options,
		QuickPairs:       quickPairs,
		VoteAgreement:    voteCell,
		VoteAgreeText:    thousands(voteCell.Agree),
		VoteComparedText: thousands(voteCell.Compared),
		VoteTotalText:    thousands(len(votes)),
		StatementTotal:   len(ds.Statements),
		BothCodedCount:   len(agreeRows) + len(disagreeRows) + len(partialRows),
		UncomparedCount:  uncompared,
		AgreeCount:       len(agreeRows),
		DisagreeCount:    len(disagreeRows),
		PartialCount:     len(partialRows),
		DisagreeRows:     disagreeRows,
		PartialRows:      partialRows,
		AgreeRows:        agreeRows,
		TransparencyRows: transpRows,
	}
}
