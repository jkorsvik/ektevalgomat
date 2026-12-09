package analysis

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// The year grid is the party x dimension x year view: for one party, in one
// dimension, in one year, what did the record say.
//
// The honest constraint is that most cells were observed once. So this does not
// interpolate, carry a value forward, or hold a position constant between two
// observations. A year with no observation is empty, and the empty cell is the
// finding: nobody has looked here yet.

// YearCell is what the record holds for one party in one dimension in one year.
type YearCell struct {
	Positions int // distinct statements with a coded position in this year
	Sum       int // sum of those positions, on the -2..+2 scale
	Min       int // lowest coded position in the cell
	Max       int // highest coded position in the cell
}

// Disagrees reports whether the cell holds positions on both sides of zero.
//
// This is the one thing a mean cannot say. Two positions, +2 and -2, average to
// 0, and 0 on this scale means "neutral / split", which is false about both: the
// party took a clear side twice, in opposite directions. A caller must show the
// spread instead of the mean, or say that the cell is split.
func (c YearCell) Disagrees() bool { return c.Min < 0 && c.Max > 0 }

// Mean is the average position in the cell, or 0 when nothing was coded.
func (c YearCell) Mean() float64 {
	if c.Positions == 0 {
		return 0
	}
	return float64(c.Sum) / float64(c.Positions)
}

// PartyYears is one party's record in one dimension, sliced by year.
type PartyYears struct {
	Party   string
	Years   map[int]YearCell
	Undated int // coded statements whose evidence carries no parseable year
}

// Total is the number of coded statements behind this row.
func (p PartyYears) Total() int {
	n := p.Undated
	for _, c := range p.Years {
		n += c.Positions
	}
	return n
}

// DimensionYears is one dimension, all parties, sliced by year.
type DimensionYears struct {
	Dimension  string
	Statements int
	Parties    []PartyYears
}

type yearObs struct {
	year, month, day int
	id               string
	pos              int
}

func parseYearObsDate(raw string) (year, month, day int, ok bool) {
	s := strings.TrimSpace(raw)
	year, ok = yearOf(s)
	if !ok {
		return 0, 0, 0, false
	}
	if len(s) >= 7 && s[4] == '-' && (len(s) == 7 || s[7] < '0' || s[7] > '9') {
		if m, err := strconv.Atoi(s[5:7]); err == nil && m >= 1 && m <= 12 {
			month = m
			if len(s) >= 10 && s[7] == '-' && (len(s) == 10 || s[10] < '0' || s[10] > '9') {
				if d, err := strconv.Atoi(s[8:10]); err == nil && d >= 1 && d <= 31 {
					day = d
				}
			}
		}
	}
	return year, month, day, true
}

// betterYearObs defines a strict, slice-order-independent ordering for multiple
// coded evidence items on the same (statement, party, year): newer date wins,
// then larger evidence id, then larger position.
func betterYearObs(a, b yearObs) bool {
	if a.year != b.year {
		return a.year > b.year
	}
	if a.month != b.month {
		return a.month > b.month
	}
	if a.day != b.day {
		return a.day > b.day
	}
	if a.id != b.id {
		return a.id > b.id
	}
	return a.pos > b.pos
}

// YearGrid slices the dataset by party, dimension and year.
//
// A statement observed in two different years counts once in each, because the
// observation is real in both: "we know they held this in 2021" and "we know
// they held this in 2024" are two facts. Two rows from the same year count once
// in that year, choosing the newest dated observation deterministically so the
// output is independent of ds.Evidence slice order. Both StatementID and
// SecondaryStatementIDs are included.
//
// years is every year that holds at least one observation anywhere, ascending,
// so a caller renders a fixed column set instead of guessing a range.
func YearGrid(ds *data.Dataset, parties []string) (rows []DimensionYears, years []int) {
	// dimension -> statement ids, in first-seen order, and each statement's dimension.
	var dimOrder []string
	stmtsByDim := map[string][]string{}
	dimOf := map[string]string{}
	for _, s := range ds.Statements {
		if _, seen := stmtsByDim[s.Dimension]; !seen {
			dimOrder = append(dimOrder, s.Dimension)
		}
		stmtsByDim[s.Dimension] = append(stmtsByDim[s.Dimension], s.ID)
		dimOf[s.ID] = s.Dimension
	}

	// (dimension, party) -> year -> statement id -> winning observation, plus
	// cell-wide min/max and the undated statement id set.
	type key struct{ dim, party string }
	chosen := map[key]map[int]map[string]yearObs{}
	mins := map[key]map[int]int{}
	maxs := map[key]map[int]int{}
	undated := map[key]map[string]bool{}
	yearSet := map[int]bool{}

	wanted := map[string]bool{}
	for _, p := range parties {
		wanted[p] = true
	}

	record := func(e data.Evidence, stmtID string) {
		dim, ok := dimOf[stmtID]
		if !ok {
			return
		}
		k := key{dim, e.PartyID}
		y, m, d, ok := parseYearObsDate(e.Date)
		if !ok {
			if undated[k] == nil {
				undated[k] = map[string]bool{}
			}
			undated[k][stmtID] = true
			return
		}
		if chosen[k] == nil {
			chosen[k] = map[int]map[string]yearObs{}
			mins[k] = map[int]int{}
			maxs[k] = map[int]int{}
		}
		if chosen[k][y] == nil {
			chosen[k][y] = map[string]yearObs{}
		}
		obs := yearObs{year: y, month: m, day: d, id: e.ID, pos: *e.Position}
		if prev, seen := chosen[k][y][stmtID]; !seen || betterYearObs(obs, prev) {
			chosen[k][y][stmtID] = obs
		}
		if v, seen := mins[k][y]; !seen || *e.Position < v {
			mins[k][y] = *e.Position
		}
		if v, seen := maxs[k][y]; !seen || *e.Position > v {
			maxs[k][y] = *e.Position
		}
		yearSet[y] = true
	}

	for _, e := range ds.Evidence {
		if e.Position == nil || !wanted[e.PartyID] {
			continue // a source without a coded position is not an observation
		}
		record(e, e.StatementID)
		for _, secID := range e.SecondaryStatementIDs {
			if secID != "" && secID != e.StatementID {
				record(e, secID)
			}
		}
	}

	for y := range yearSet {
		years = append(years, y)
	}
	sort.Ints(years)

	for _, dim := range dimOrder {
		row := DimensionYears{Dimension: dim, Statements: len(stmtsByDim[dim])}
		for _, p := range parties {
			k := key{dim, p}
			py := PartyYears{Party: p, Years: map[int]YearCell{}, Undated: len(undated[k])}
			for y, stmts := range chosen[k] {
				sum := 0
				for _, obs := range stmts {
					sum += obs.pos
				}
				py.Years[y] = YearCell{
					Positions: len(stmts),
					Sum:       sum,
					Min:       mins[k][y],
					Max:       maxs[k][y],
				}
			}
			if py.Total() == 0 {
				continue // nothing known here: an absent row beats an empty one
			}
			row.Parties = append(row.Parties, py)
		}
		if len(row.Parties) > 0 {
			rows = append(rows, row)
		}
	}
	return rows, years
}
