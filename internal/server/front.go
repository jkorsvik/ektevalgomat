package server

import (
	"fmt"
	"math"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/analysis"
	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

// frontReceipts holds the precomputed, live-data-driven figures for the
// three-card cross-spectrum receipt strip on the front page. Computed once at
// startup inside initStartupState so GET / pays zero per-request recomputation
// and no figure can drift from the embedded datasets.
type frontReceipts struct {
	PartyCount int

	// Card 1 — Penger inn (/penger)
	FinanceYear      string
	FinanceTable     string
	FinanceTotalMill string
	FinanceStateMill string

	// Card 2 — På tvers av blokkene (/utsagn/1)
	LobbyStatementNumber int
	LobbyDoc             string
	LobbyVoteDate        string
	LobbyForText         string
	LobbyMotText         string
	LobbyForCount        int
	LobbyMotCount        int
	CrossPairLabel       string
	CrossPairPct         int
	CrossPairCompared    string

	// Card 3 — Penger ut (/budsjett#rammevedtak-2027)
	BudgetYear         int
	BudgetVoteDate     string
	BudgetVoteFor      int
	BudgetVoteMot      int
	BudgetVedtattDelta string
	BudgetInnstDoc     string
	BudgetAltCount     int
	BudgetAltParties   []string
	BudgetAltText      string

	// Compact "Hva skjer på Stortinget nå?" strip (/na)
	NowSession     string
	NowVotes       int
	NowDeviations  int
	NowProposals   int
	NowQuestions   int
	NowAudits      int
	NowSummaryText string
}

// frontPartyProseName formats a party for running Norwegian prose:
// single-letter abbreviations ("H", "R", "V") expand to their full short name
// ("Høyre", "Rødt", "Venstre"), while multi-letter abbreviations ("Ap", "SV",
// "Sp", "FrP", "KrF", "MDG") stay concise.
func frontPartyProseName(p data.Party) string {
	if len([]rune(p.Short)) == 1 && p.Name != "" {
		return p.Name
	}
	return p.Short
}

// joinNorwegianList joins items with commas and " og " before the final item.
func joinNorwegianList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	default:
		return strings.Join(items[:len(items)-1], ", ") + " og " + items[len(items)-1]
	}
}

func buildFrontReceipts(ds *data.Dataset) frontReceipts {
	byID := make(map[string]data.Party, len(ds.Parties))
	partyIDs := make([]string, 0, len(ds.Parties))
	for _, p := range ds.Parties {
		byID[p.ID] = p
		partyIDs = append(partyIDs, p.ID)
	}

	// --- Card 1: Penger inn (latest SSB finance year across all 9 parties) ---
	years := data.FinanceYears()
	latestYear := ""
	if len(years) > 0 {
		latestYear = years[len(years)-1]
	}
	finTable, _, _, _, _ := data.FinanceSource()
	var sumIncome, sumState int64
	for _, p := range ds.Parties {
		if f, ok := data.FinanceFor(p.ID, latestYear); ok {
			if f.Income != nil {
				sumIncome += *f.Income
			}
			if f.StateSupport != nil {
				sumState += *f.StateSupport
			}
		}
	}

	// --- Card 2: På tvers av blokkene (utsagn-01 + Innst. 135 S + roll-call agreement) ---
	lobbyNum := 1
	if st, ok := ds.Statement("utsagn-01"); ok {
		lobbyNum = st.Number
	}
	lobbyDoc := ""
	lobbyVoteDate := ""
	for _, e := range ds.Evidence {
		if e.StatementID != "utsagn-01" {
			continue
		}
		if e.EvidenceType == "innstilling" && lobbyDoc == "" && e.SourceName != "" {
			lobbyDoc = e.SourceName
		}
		if e.EvidenceType == "vedtak" && lobbyVoteDate == "" && e.Date != "" {
			lobbyVoteDate = dateNO(e.Date)
		}
	}

	var lobbyFor, lobbyMot []string
	for _, p := range ds.Parties {
		cell := scoring.ComputeCell(ds, "utsagn-01", p.ID)
		if cell.PartyPosition == nil {
			continue
		}
		switch {
		case *cell.PartyPosition > 0:
			lobbyFor = append(lobbyFor, frontPartyProseName(p))
		case *cell.PartyPosition < 0:
			lobbyMot = append(lobbyMot, frontPartyProseName(p))
		}
	}

	// Live cross-block roll-call agreement for Ap & Høyre from data.Votes().
	votes := data.Votes()
	pairs := analysis.VoteAgreement(votes, partyIDs, 100)
	crossPairLabel := frontPartyProseName(byID["ap"]) + " og " + frontPartyProseName(byID["h"])
	crossPairPct := 0
	crossPairCompared := ""
	for _, pair := range pairs {
		if (pair.A == "ap" && pair.B == "h") || (pair.A == "h" && pair.B == "ap") {
			crossPairPct = int(math.Round(pair.Pct()))
			crossPairCompared = thousands(pair.Compared)
			break
		}
	}

	// --- Card 3: Penger ut (2027 rammevedtak + 6 single-party alternatives) ---
	bf := data.BudgetFrames2027Data()
	vedtattDelta := formatMrdRounded(bf.Totals.Values["vedtatt"].ChangeKr)

	preferredAltOrder := []string{"frp", "h", "krf", "v", "sv", "mdg"}
	partyColKeys := make(map[string]bool, len(bf.Columns))
	for _, c := range bf.Columns {
		if c.Kind == "party" {
			partyColKeys[c.Key] = true
		}
	}
	altParties := make([]string, 0, len(partyColKeys))
	seenAlt := make(map[string]bool, len(partyColKeys))
	for _, key := range preferredAltOrder {
		if !partyColKeys[key] {
			continue
		}
		if _, ok := bf.Totals.Values[key]; !ok {
			continue
		}
		altParties = append(altParties, partyShortLabel(ds, key))
		seenAlt[key] = true
	}
	for _, c := range bf.Columns {
		if c.Kind != "party" || seenAlt[c.Key] {
			continue
		}
		if _, ok := bf.Totals.Values[c.Key]; !ok {
			continue
		}
		altParties = append(altParties, partyShortLabel(ds, c.Key))
		seenAlt[c.Key] = true
	}

	return withFrontNowInflections(frontReceipts{
		PartyCount: len(ds.Parties),

		FinanceYear:      latestYear,
		FinanceTable:     finTable,
		FinanceTotalMill: formatMillGrouped(sumIncome),
		FinanceStateMill: formatMillGrouped(sumState),

		LobbyStatementNumber: lobbyNum,
		LobbyDoc:             lobbyDoc,
		LobbyVoteDate:        lobbyVoteDate,
		LobbyForText:         joinNorwegianList(lobbyFor),
		LobbyMotText:         joinNorwegianList(lobbyMot),
		LobbyForCount:        len(lobbyFor),
		LobbyMotCount:        len(lobbyMot),
		CrossPairLabel:       crossPairLabel,
		CrossPairPct:         crossPairPct,
		CrossPairCompared:    crossPairCompared,

		BudgetYear:         bf.Year,
		BudgetVoteDate:     norwegianLongDate(bf.Vote.Date),
		BudgetVoteFor:      bf.Vote.For,
		BudgetVoteMot:      bf.Vote.Mot,
		BudgetVedtattDelta: vedtattDelta,
		BudgetInnstDoc:     bf.Sources.Innst2S.Document,
		BudgetAltCount:     len(altParties),
		BudgetAltParties:   altParties,
		BudgetAltText:      strings.Join(altParties, ", "),

		NowSession:    "2026-2027",
		NowVotes:      countNonUnanimousVotesForSession(votes, "2026-2027"),
		NowDeviations: countRecentDeviations(),
		NowProposals:  len(data.ProposalsForSession("2026-2027")),
		NowQuestions:  data.QuestionsSummary().Counts.Questions,
		NowAudits:     len(data.AuditReports()),
	})
}

func formatFrontNowSummary(votes, deviations, proposals, questions, audits int) string {
	return fmt.Sprintf("%s, %s, %s, %s og %s.",
		pluralNO(votes, "delt votering", "delte voteringer"),
		pluralNO(deviations, "avvik fra partilinjen", "avvik fra partilinjen"),
		pluralNO(proposals, "nytt forslag", "nye forslag"),
		pluralNO(questions, "skriftlig spørsmål", "skriftlige spørsmål"),
		pluralNO(audits, "kontrollrapport", "kontrollrapporter"),
	)
}

func withFrontNowInflections(r frontReceipts) frontReceipts {
	r.NowSummaryText = formatFrontNowSummary(r.NowVotes, r.NowDeviations, r.NowProposals, r.NowQuestions, r.NowAudits)
	return r
}

func countNonUnanimousVotesForSession(votes []data.Vote, session string) int {
	n := 0
	for _, v := range votes {
		if !v.Unanimous && v.Session == session {
			n++
		}
	}
	return n
}

func countRecentDeviations() int {
	n := 0
	for _, pv := range data.PersonVoteSummary().Persons {
		n += len(pv.RecentDeviations)
	}
	return n
}
