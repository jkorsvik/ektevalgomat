package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// The proposals index is generated data: every record in the tracked Storting sessions
// that carries named proposers, from data.stortinget.no, built by
// tools/analytics/build_proposals_index.py.
//
// It answers a question the dataset could not: what did each party actually put on
// the table? A programme is a promise, a vote is a decision, and a representative
// proposal is the initiative in between. Counting them per party is the cheapest
// available measure of where a party spent political capital in a session.
//
// A proposal is attributed to every proposer's party. Most are co-signed, so
// picking the first signer would undercount the others, and the per-party counts
// therefore sum to more than the number of proposals.
//
//go:embed proposals/index.json
var proposalsIndexJSON []byte

// Proposer is one person who signed a proposal.
type Proposer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	PartyName string `json:"party_name"`
	// PartyID is empty for a party the dataset does not score, which is kept
	// rather than dropped: the proposal is real even when its signer is not scored.
	PartyID string `json:"party_id"`
}

// Proposal is one record that carries proposers.
type Proposal struct {
	ID        string `json:"id"`
	Session   string `json:"session"`
	UpdatedAt string `json:"updated_at"`
	Reference string `json:"reference"`
	Title     string `json:"title"`
	// StatusCode is the source's own code, not an interpretation. The values seen
	// are 1, 2, 3 and 5; what each means is the source's business.
	StatusCode  *int       `json:"status_code"`
	CommitteeID string     `json:"committee_id"`
	Committee   string     `json:"committee"`
	Subjects    []string   `json:"subjects"`
	Proposers   []Proposer `json:"proposers"`
}

type proposalsSource struct {
	Name        string   `json:"name"`
	API         string   `json:"api"`
	HumanURL    string   `json:"human_url"`
	Session     string   `json:"session"`
	Sessions    []string `json:"sessions,omitempty"`
	RetrievedAt string   `json:"retrieved_at"`
	Note        string   `json:"note"`
}

type proposalsIndexFile struct {
	Source                       proposalsSource   `json:"source"`
	Parties                      map[string]string `json:"parties"`
	Proposals                    []Proposal        `json:"proposals"`
	ProposalsPerParty            map[string]int    `json:"proposals_per_party"`
	ProposalsBySessionCount      map[string]int    `json:"proposals_by_session,omitempty"`
	UnscoredParties              map[string]int    `json:"unscored_parties"`
	ScoredPartiesWithoutProposal []string          `json:"scored_parties_without_proposals"`
	RecordsWithoutProposers      int               `json:"records_without_proposers"`
}

var proposalsIndexDoc = mustLoadProposals()

func mustLoadProposals() proposalsIndexFile {
	var idx proposalsIndexFile
	if err := json.Unmarshal(proposalsIndexJSON, &idx); err != nil {
		panic(fmt.Sprintf("internal/data/proposals/index.json is not valid: %v", err))
	}
	if len(idx.Proposals) == 0 {
		panic("internal/data/proposals/index.json holds no proposals; run tools/analytics/build_proposals_index.py")
	}
	if idx.Source.RetrievedAt == "" || idx.Source.Session == "" {
		panic("internal/data/proposals/index.json has no provenance")
	}
	return idx
}

func compareProposalsNewestFirst(a, b Proposal) bool {
	if a.Session != b.Session {
		return a.Session > b.Session
	}
	if a.UpdatedAt != b.UpdatedAt {
		return a.UpdatedAt > b.UpdatedAt
	}
	ai, aErr := strconv.Atoi(a.ID)
	bi, bErr := strconv.Atoi(b.ID)
	if aErr == nil && bErr == nil && ai != bi {
		return ai > bi
	}
	return a.ID > b.ID
}

// Proposals returns every proposal across covered sessions, newest session and date first.
func Proposals() []Proposal { return proposalsIndexDoc.Proposals }

// ProposalSession returns the session label the index covers.
func ProposalSession() string { return proposalsIndexDoc.Source.Session }

// ProposalSessions returns the covered Storting sessions, newest first.
func ProposalSessions() []string {
	if len(proposalsIndexDoc.Source.Sessions) > 0 {
		return append([]string(nil), proposalsIndexDoc.Source.Sessions...)
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range proposalsIndexDoc.Proposals {
		if p.Session != "" && !seen[p.Session] {
			seen[p.Session] = true
			out = append(out, p.Session)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] })
	return out
}

// ProposalsSourceInfo returns the provenance of the index.
func ProposalsSourceInfo() (name, api, humanURL, retrievedAt, note string) {
	s := proposalsIndexDoc.Source
	return s.Name, s.API, s.HumanURL, s.RetrievedAt, s.Note
}

// UnscoredParties returns the parties that appear as proposers but are not scored
// by the dataset, with how many signatures they contributed.
func UnscoredParties() map[string]int { return proposalsIndexDoc.UnscoredParties }

// RecordsWithoutProposers is how many records in the sessions were excluded because
// no person was named as a proposer: committee reports, delegation reports and
// other business. Stated so the exclusion is visible rather than implied.
func RecordsWithoutProposers() int { return proposalsIndexDoc.RecordsWithoutProposers }

// ProposalsPerParty derives the per-party count from the proposals themselves.
// Derived, never read from the stored map, so a stale count cannot be shown.
func ProposalsPerParty() map[string]int {
	counts := map[string]int{}
	for _, p := range Proposals() {
		seen := map[string]bool{}
		for _, proposer := range p.Proposers {
			if proposer.PartyID == "" || seen[proposer.PartyID] {
				continue
			}
			seen[proposer.PartyID] = true
			counts[proposer.PartyID]++
		}
	}
	return counts
}

// ProposalsForSession returns every proposal belonging to the given session,
// ordered deterministically newest first.
func ProposalsForSession(session string) []Proposal {
	if session == "" {
		return nil
	}
	var out []Proposal
	for _, p := range Proposals() {
		if p.Session == session {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return compareProposalsNewestFirst(out[i], out[j])
	})
	return out
}

// ProposalsBySession groups proposals by session, each slice ordered newest first.
func ProposalsBySession() map[string][]Proposal {
	grouped := map[string][]Proposal{}
	for _, p := range Proposals() {
		grouped[p.Session] = append(grouped[p.Session], p)
	}
	for ses, list := range grouped {
		sort.SliceStable(list, func(i, j int) bool {
			return compareProposalsNewestFirst(list[i], list[j])
		})
		grouped[ses] = list
	}
	return grouped
}

// ProposalsForParty returns the proposals one party signed, newest session first.
func ProposalsForParty(partyID string) []Proposal {
	var out []Proposal
	for _, p := range Proposals() {
		for _, proposer := range p.Proposers {
			if proposer.PartyID == partyID {
				out = append(out, p)
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return compareProposalsNewestFirst(out[i], out[j])
	})
	return out
}

// ProposalsForPerson returns every proposal where the given person ID appears as
// a proposer, sorted deterministically newest session first, then UpdatedAt DESC, then ID DESC.
func ProposalsForPerson(personID string) []Proposal {
	if personID == "" {
		return nil
	}
	var out []Proposal
	for _, p := range Proposals() {
		for _, proposer := range p.Proposers {
			if proposer.ID == personID {
				out = append(out, p)
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return compareProposalsNewestFirst(out[i], out[j])
	})
	return out
}
