package server

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// The 2027 Rammevedtak & party-alternative section of /budsjett.
//
// Unlike the 2025-2026 committee innstilling table (where parties only appear in
// committees they sit on), Innst. 2 S (2026-2027) Table 3.2 and Forslag nr. 84
// cover all 22 rammeområder completely for Prop. 1 S, the adopted budget frame,
// and all six single-party alternatives (FrP, H, SV, MDG, KrF, V). Because every
// column spans the exact same 22 areas, the Sum row is 100% comparable.

type rammer2027Section struct {
	Year          int
	Session       string
	InnstDoc      string
	InnstTitle    string
	InnstDate     string
	InnstURL      string
	SakID         int
	VoteringID    int
	VoteDate      string
	VoteDateHuman string
	SakURL        string
	VoteringURL   string
	ForslagTitle  string
	VoteringTema  string
	VoteFor       int
	VoteMot       int
	VoteAbsent    int
	PartiesFor    []rammer2027PartyVote
	PartiesMot    []rammer2027PartyVote
	Proposals     []rammer2027Proposal
	Cols          []rammer2027Col
	Rows          []rammer2027Row
	Totals        rammer2027TotalRow
	Sort          string
}

type rammer2027PartyVote struct {
	Party        string // canonical party id (e.g. "rodt")
	Label        string // short party label (e.g. "R")
	Seats        int    // seats cast for this side (for or mot)
	IkkeTilstede int
}

type rammer2027Proposal struct {
	Number      int
	Proposer    string
	PartyLabels string
	Text        string
}

type rammer2027Col struct {
	Key   string
	Party string // canonical party id, empty for "vedtatt"
	Label string
	Joint bool
}

type rammer2027Cell struct {
	ChangeKr int64
	Change   string
	Class    string // "up", "down", or "flat"
	Bucket   int    // 0..5
}

type rammer2027Row struct {
	Area      int
	Name      string
	Committee string
	Prop1s    string
	Cells     []rammer2027Cell
	Spread    string
	SpreadKr  int64
	PeakKr    int64
}

type rammer2027TotalRow struct {
	Label         string
	Prop1s        string
	VedtattAmount string
	VedtattChange string
	ForlikChange  string
	Cells         []rammer2027Cell
	Spread        string
}

// formatMrdRounded formats a krone deviation as signed billions with one comma
// decimal, rounding half away from zero and never emitting a signed zero (−0,0).
func formatMrdRounded(kr int64) string {
	neg := kr < 0
	abs := kr
	if neg {
		abs = -abs
	}
	tenthsTotal := (abs + 50_000_000) / 100_000_000
	if tenthsTotal == 0 {
		return "0,0"
	}
	whole := tenthsTotal / 10
	tenths := tenthsTotal % 10
	sign := "+"
	if neg {
		sign = "−"
	}
	return sign + strconv.FormatInt(whole, 10) + "," + strconv.FormatInt(tenths, 10)
}

// formatMrdAmountRounded formats a krone amount (baseline or spread) as billions
// with one comma decimal, unsigned when positive, U+2212 when negative, and
// Norwegian non-breaking space grouping on the integer part.
func formatMrdAmountRounded(kr int64) string {
	neg := kr < 0
	abs := kr
	if neg {
		abs = -abs
	}
	tenthsTotal := (abs + 50_000_000) / 100_000_000
	if tenthsTotal == 0 {
		return "0,0"
	}
	whole := tenthsTotal / 10
	tenths := tenthsTotal % 10
	out := nok(whole) + "," + strconv.FormatInt(tenths, 10)
	if neg {
		return "−" + out
	}
	return out
}

func rammerCellClass(kr int64, formatted string) string {
	if formatted == "0,0" || kr == 0 {
		return "flat"
	}
	if kr > 0 {
		return "up"
	}
	return "down"
}

func rammerBucket(v, peak int64, formatted string) int {
	if formatted == "0,0" || v == 0 || peak <= 0 {
		return 0
	}
	if v < 0 {
		v = -v
	}
	b := int((v*5 + peak - 1) / peak)
	if b < 1 {
		b = 1
	}
	if b > 5 {
		b = 5
	}
	return b
}

func partyShortLabel(ds *data.Dataset, pid string) string {
	if ds != nil {
		if p, ok := ds.Party(pid); ok && p.Short != "" {
			return p.Short
		}
	}
	return pid
}

// budget2027AreaSplit sums deviations from Prop. 1 S separately for
// expenditure-side areas (1..20) and tax/dividend revenue areas (21..22),
// where Stortinget books revenues with a minus sign.
func budget2027AreaSplit(f data.BudgetFrames2027, key string) (spendingChangeKr, revenueChangeKr int64) {
	for _, a := range f.Areas {
		val, ok := a.Values[key]
		if !ok {
			continue
		}
		if a.Area >= 21 {
			revenueChangeKr += val.ChangeKr
		} else {
			spendingChangeKr += val.ChangeKr
		}
	}
	return spendingChangeKr, revenueChangeKr
}

// cleanProposalText tidies verified typographical artefacts in Stortinget's raw
// voteringsforslag text (e.g. duplicate "mrd. kroner mill. kroner" in Forslag
// nr. 82 and an unmatched trailing "»" without an opening "«" in Forslag nr. 83)
// without mutating the verbatim raw dataset in rammer-2027.json.
func cleanProposalText(text string) string {
	cleaned := strings.ReplaceAll(text, "mrd. kroner mill. kroner", "mrd. kroner")
	cleaned = strings.TrimSpace(cleaned)
	if strings.HasSuffix(cleaned, "»") && !strings.Contains(cleaned, "«") {
		cleaned = strings.TrimSuffix(cleaned, "»")
	}
	return cleaned
}

func buildRammer2027Section(ds *data.Dataset) rammer2027Section {
	f := data.BudgetFrames2027Data()

	s := rammer2027Section{
		Year:          f.Year,
		Session:       f.Session,
		InnstDoc:      f.Sources.Innst2S.Document,
		InnstTitle:    f.Sources.Innst2S.Title,
		InnstDate:     f.Sources.Innst2S.Date,
		InnstURL:      f.Sources.Innst2S.URL,
		SakID:         f.Sources.Rammevedtak.SakID,
		VoteringID:    f.Sources.Rammevedtak.VoteringID,
		VoteDate:      f.Vote.Date,
		VoteDateHuman: "7. desember 2026",
		SakURL:        f.Sources.Rammevedtak.SakURL,
		VoteringURL:   f.Sources.Rammevedtak.VoteringURL,
		ForslagTitle:  f.Sources.Rammevedtak.ForslagTitle,
		VoteringTema:  f.Vote.VoteringTema,
		VoteFor:       f.Vote.For,
		VoteMot:       f.Vote.Mot,
		VoteAbsent:    f.Vote.IkkeTilstede,
	}

	for _, vp := range f.Vote.Parties {
		lbl := partyShortLabel(ds, vp.Party)
		if vp.For > 0 {
			s.PartiesFor = append(s.PartiesFor, rammer2027PartyVote{
				Party: vp.Party, Label: lbl, Seats: vp.For, IkkeTilstede: vp.IkkeTilstede,
			})
		}
		if vp.Mot > 0 {
			s.PartiesMot = append(s.PartiesMot, rammer2027PartyVote{
				Party: vp.Party, Label: lbl, Seats: vp.Mot, IkkeTilstede: vp.IkkeTilstede,
			})
		}
	}

	for _, p := range f.AdoptedProposals {
		labels := make([]string, 0, len(p.Parties))
		for _, pid := range p.Parties {
			labels = append(labels, partyShortLabel(ds, pid))
		}
		s.Proposals = append(s.Proposals, rammer2027Proposal{
			Number:      p.Number,
			Proposer:    p.Proposer,
			PartyLabels: strings.Join(labels, ", "),
			Text:        cleanProposalText(p.Text),
		})
	}

	// Display deviation columns in canonical comparison order:
	// adopted 7 Dec frame first (joint), then all six single-party 2027 alternatives.
	displayKeys := []string{"vedtatt", "frp", "h", "sv", "mdg", "krf", "v"}
	colByKey := make(map[string]data.BudgetFrameCol2027, len(f.Columns))
	for _, c := range f.Columns {
		colByKey[c.Key] = c
	}
	for _, k := range displayKeys {
		c, ok := colByKey[k]
		if !ok {
			continue
		}
		lbl := c.Label
		if c.Party != "" {
			lbl = partyShortLabel(ds, c.Party)
		}
		s.Cols = append(s.Cols, rammer2027Col{
			Key:   c.Key,
			Party: c.Party,
			Label: lbl,
			Joint: c.Kind != "party",
		})
	}

	for _, a := range f.Areas {
		var peak, lo, hi int64
		for i, col := range s.Cols {
			chg := a.Values[col.Key].ChangeKr
			abs := chg
			if abs < 0 {
				abs = -abs
			}
			if abs > peak {
				peak = abs
			}
			if i == 0 || chg < lo {
				lo = chg
			}
			if i == 0 || chg > hi {
				hi = chg
			}
		}
		cells := make([]rammer2027Cell, 0, len(s.Cols))
		for _, col := range s.Cols {
			chg := a.Values[col.Key].ChangeKr
			formatted := formatMrdRounded(chg)
			cells = append(cells, rammer2027Cell{
				ChangeKr: chg,
				Change:   formatted,
				Class:    rammerCellClass(chg, formatted),
				Bucket:   rammerBucket(chg, peak, formatted),
			})
		}
		s.Rows = append(s.Rows, rammer2027Row{
			Area:      a.Area,
			Name:      a.Name,
			Committee: a.Committee,
			Prop1s:    formatMrdAmountRounded(a.Prop1sKr),
			Cells:     cells,
			Spread:    formatMrdAmountRounded(hi - lo),
			SpreadKr:  hi - lo,
			PeakKr:    peak,
		})
	}

	var totPeak, totLo, totHi int64
	for i, col := range s.Cols {
		chg := f.Totals.Values[col.Key].ChangeKr
		abs := chg
		if abs < 0 {
			abs = -abs
		}
		if abs > totPeak {
			totPeak = abs
		}
		if i == 0 || chg < totLo {
			totLo = chg
		}
		if i == 0 || chg > totHi {
			totHi = chg
		}
	}
	totCells := make([]rammer2027Cell, 0, len(s.Cols))
	for _, col := range s.Cols {
		chg := f.Totals.Values[col.Key].ChangeKr
		formatted := formatMrdRounded(chg)
		totCells = append(totCells, rammer2027Cell{
			ChangeKr: chg,
			Change:   formatted,
			Class:    rammerCellClass(chg, formatted),
			Bucket:   rammerBucket(chg, totPeak, formatted),
		})
	}
	s.Totals = rammer2027TotalRow{
		Label:         "Sum (alle 22 områder)",
		Prop1s:        formatMrdAmountRounded(f.Totals.Prop1sKr),
		VedtattAmount: formatMrdAmountRounded(f.Totals.Values["vedtatt"].AmountKr),
		VedtattChange: formatMrdRounded(f.Totals.Values["vedtatt"].ChangeKr),
		ForlikChange:  formatMrdRounded(f.Totals.Values["forlik"].ChangeKr),
		Cells:         totCells,
		Spread:        formatMrdAmountRounded(totHi - totLo),
	}
	return s
}

func sortRammer2027Rows(s rammer2027Section, mode string) rammer2027Section {
	rows := make([]rammer2027Row, len(s.Rows))
	copy(rows, s.Rows)
	s.Rows = rows
	switch mode {
	case "spredning":
		sort.SliceStable(s.Rows, func(i, j int) bool { return s.Rows[i].SpreadKr > s.Rows[j].SpreadKr })
	case "storrelse":
		sort.SliceStable(s.Rows, func(i, j int) bool { return s.Rows[i].PeakKr > s.Rows[j].PeakKr })
	default:
		mode = ""
	}
	s.Sort = mode
	return s
}
