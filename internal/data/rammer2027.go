package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
)

//go:embed budget/rammer-2027.json
var budgetFrames2027JSON []byte

// BudgetFrames2027 holds the 2027 statsbudsjett rammevedtak (adopted 2026-12-07
// in sak 200449, votering_id=28829) alongside all 22 rammeområder from
// Innst. 2 S (2026–2027) Table 3.2 (Prop. 1 S, innstillingsforlik, and the six
// single-party alternative budgets). Every monetary figure is exact kroner.
type BudgetFrames2027 struct {
	Year             int                       `json:"year"`
	Session          string                    `json:"session"`
	Unit             string                    `json:"unit"`
	Sources          BudgetFrames2027Sources   `json:"sources"`
	Vote             BudgetFrameVote2027       `json:"vote"`
	AdoptedProposals []BudgetFrameProposal2027 `json:"adopted_proposals"`
	Columns          []BudgetFrameCol2027      `json:"columns"`
	Areas            []BudgetFrameArea2027     `json:"areas"`
	Totals           BudgetFrameTotals2027     `json:"totals"`
}

// BudgetFrames2027Sources carries the verified primary source links and metadata.
type BudgetFrames2027Sources struct {
	Innst2S     BudgetFrameInnstSource2027 `json:"innst_2s"`
	Rammevedtak BudgetFrameVoteSource2027  `json:"rammevedtak"`
}

// BudgetFrameInnstSource2027 describes Innst. 2 S (2026–2027).
type BudgetFrameInnstSource2027 struct {
	Document string `json:"document"`
	Title    string `json:"title"`
	Date     string `json:"date"`
	URL      string `json:"url"`
}

// BudgetFrameVoteSource2027 describes the Stortinget rammevedtak vote (vid=28829).
type BudgetFrameVoteSource2027 struct {
	SakID        int    `json:"sak_id"`
	VoteringID   int    `json:"votering_id"`
	Date         string `json:"date"`
	SakURL       string `json:"sak_url"`
	VoteringURL  string `json:"votering_url"`
	ForslagNr    int    `json:"forslag_nr"`
	ForslagTitle string `json:"forslag_title"`
	VoteringTema string `json:"votering_tema"`
}

// BudgetFrameVote2027 is the official vote outcome for votering_id=28829.
type BudgetFrameVote2027 struct {
	SakID        int                        `json:"sak_id"`
	VoteringID   int                        `json:"votering_id"`
	Date         string                     `json:"date"`
	Adopted      bool                       `json:"adopted"`
	VoteringTema string                     `json:"votering_tema"`
	For          int                        `json:"for"`
	Mot          int                        `json:"mot"`
	IkkeTilstede int                        `json:"ikke_tilstede"`
	Parties      []BudgetFramePartyVote2027 `json:"parties"`
}

// BudgetFramePartyVote2027 is one party's seat breakdown in the rammevedtak vote.
type BudgetFramePartyVote2027 struct {
	Party        string `json:"party"`
	For          int    `json:"for"`
	Mot          int    `json:"mot"`
	IkkeTilstede int    `json:"ikke_tilstede"`
}

// BudgetFrameProposal2027 is one adopted companion proposal (Forslag nr. 76–83).
type BudgetFrameProposal2027 struct {
	Number     int      `json:"number"`
	Proposer   string   `json:"proposer"`
	Parties    []string `json:"parties"`
	Betegnelse string   `json:"betegnelse"`
	Text       string   `json:"text"`
}

// BudgetFrameCol2027 describes one column of the 2027 rammeområde comparison.
type BudgetFrameCol2027 struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"` // "government", "adopted", "forlik", or "party"
	Party   string   `json:"party,omitempty"`
	Parties []string `json:"parties,omitempty"`
	Label   string   `json:"label"`
	Header  string   `json:"header"`
}

// BudgetFrameValue2027 is an exact krone amount and its deviation from Prop. 1 S.
type BudgetFrameValue2027 struct {
	AmountKr int64 `json:"amount_kr"`
	ChangeKr int64 `json:"change_kr"`
}

// BudgetFrameArea2027 is one rammeområde (1..22) across all columns.
type BudgetFrameArea2027 struct {
	Area      int                             `json:"area"`
	Name      string                          `json:"name"`
	Committee string                          `json:"committee"`
	Prop1sKr  int64                           `json:"prop1s_kr"`
	Values    map[string]BudgetFrameValue2027 `json:"values"`
}

// BudgetFrameTotals2027 is the official Sum row across all 22 rammeområder.
type BudgetFrameTotals2027 struct {
	Label    string                          `json:"label"`
	Prop1sKr int64                           `json:"prop1s_kr"`
	Values   map[string]BudgetFrameValue2027 `json:"values"`
}

var (
	budgetFrames2027Doc = mustLoadBudgetFrames2027()
	rammeAreaNames2027  = buildRammeAreaNames(budgetFrames2027Doc)
)

func mustLoadBudgetFrames2027() BudgetFrames2027 {
	var f BudgetFrames2027
	if err := json.Unmarshal(budgetFrames2027JSON, &f); err != nil {
		panic(fmt.Sprintf("internal/data/budget/rammer-2027.json is not valid: %v", err))
	}
	return f
}

func buildRammeAreaNames(f BudgetFrames2027) map[int]string {
	m := make(map[int]string, len(f.Areas))
	for _, a := range f.Areas {
		m[a.Area] = a.Name
	}
	return m
}

// BudgetFrames2027Data returns a copy of the embedded 2027 rammevedtak and
// Table 3.2 dataset so callers cannot mutate the package-level singleton.
func BudgetFrames2027Data() BudgetFrames2027 {
	out := budgetFrames2027Doc
	out.Vote.Parties = append([]BudgetFramePartyVote2027(nil), budgetFrames2027Doc.Vote.Parties...)
	out.AdoptedProposals = make([]BudgetFrameProposal2027, len(budgetFrames2027Doc.AdoptedProposals))
	for i, p := range budgetFrames2027Doc.AdoptedProposals {
		p.Parties = append([]string(nil), p.Parties...)
		out.AdoptedProposals[i] = p
	}
	out.Columns = make([]BudgetFrameCol2027, len(budgetFrames2027Doc.Columns))
	for i, c := range budgetFrames2027Doc.Columns {
		c.Parties = append([]string(nil), c.Parties...)
		out.Columns[i] = c
	}
	out.Areas = make([]BudgetFrameArea2027, len(budgetFrames2027Doc.Areas))
	for i, a := range budgetFrames2027Doc.Areas {
		a.Values = maps.Clone(a.Values)
		out.Areas[i] = a
	}
	out.Totals.Values = maps.Clone(budgetFrames2027Doc.Totals.Values)
	return out
}

// RammeAreaName returns the official Norwegian name of rammeområde 1..22
// from Innst. 2 S (2026–2027) Table 3.2, or "" if out of range.
func RammeAreaName(area int) string {
	return rammeAreaNames2027[area]
}
