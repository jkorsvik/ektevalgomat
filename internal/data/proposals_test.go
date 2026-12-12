package data

import (
	"testing"
	"time"
)

// The proposals index is a copy of the Storting's own session lists, so the tests are
// about the copy being faithful. The per-party counts are a political claim, which
// makes them the part most worth checking twice.
func TestProposalsIndexIsComplete(t *testing.T) {
	proposals := Proposals()
	if len(proposals) <= 362 {
		t.Fatalf("index holds %d proposals, expected multi-session corpus (> 362)", len(proposals))
	}
	bySession := ProposalsBySession()
	if got26 := len(ProposalsForSession("2026-2027")); got26 < 100 || len(bySession["2026-2027"]) != got26 {
		t.Fatalf("2026-2027 has %d proposals (BySession=%d), want >= 100", got26, len(bySession["2026-2027"]))
	}
	if got25 := len(ProposalsForSession("2025-2026")); got25 < 250 || len(bySession["2025-2026"]) != got25 {
		t.Fatalf("2025-2026 has %d proposals (BySession=%d), want >= 250", got25, len(bySession["2025-2026"]))
	}
	if len(ProposalsForSession("2026-2027"))+len(ProposalsForSession("2025-2026")) != len(proposals) {
		t.Errorf("session sums do not match total proposals %d", len(proposals))
	}
	seenIDs := map[string]bool{}
	for _, p := range proposals {
		if seenIDs[p.ID] {
			t.Errorf("duplicate proposal ID %s across sessions", p.ID)
		}
		seenIDs[p.ID] = true
		if p.ID == "" || p.Reference == "" || p.Title == "" || p.Session == "" || p.UpdatedAt == "" {
			t.Errorf("incomplete proposal: %+v", p)
		}
		if _, err := time.Parse("2006-01-02", p.UpdatedAt); err != nil {
			t.Errorf("proposal %s has non-ISO updated_at %q: %v", p.ID, p.UpdatedAt, err)
		}
		if len(p.Proposers) == 0 {
			t.Errorf("%s has no proposer but was stored", p.Reference)
		}
	}
	if RecordsWithoutProposers() == 0 {
		t.Error("no excluded records reported: the exclusion would be invisible")
	}
}

// Every proposer must be attributable, and the only allowed empty party id is a
// party the dataset does not score, which must be named in the report.
func TestProposersAreAttributable(t *testing.T) {
	known := map[string]bool{}
	for _, p := range Store.Parties {
		known[p.ID] = true
	}
	unscored := UnscoredParties()
	empty := map[string]int{}
	for _, p := range Proposals() {
		for _, proposer := range p.Proposers {
			if proposer.PartyID == "" {
				empty[proposer.PartyName]++
				continue
			}
			if !known[proposer.PartyID] {
				t.Errorf("%s: unknown party id %q", p.Reference, proposer.PartyID)
			}
		}
	}
	for name, n := range empty {
		if _, reported := unscored[name]; !reported {
			t.Errorf("%d signatures from unscored party %q are not in the report", n, name)
		}
	}
	for name, n := range unscored {
		if n <= 0 {
			t.Errorf("unscored party %q reported with %d signatures", name, n)
		}
	}
}

// The per-party count is derived. It must equal the stored map, which is only a
// receipt from the builder: if the two ever disagree, the stored one is wrong.
func TestProposalsPerPartyIsDerivedAndMatchesTheReceipt(t *testing.T) {
	derived := ProposalsPerParty()
	stored := proposalsIndexDoc.ProposalsPerParty
	if len(derived) == 0 {
		t.Fatal("no per-party count derived")
	}
	for id, n := range stored {
		if derived[id] != n {
			t.Errorf("party %s: derived %d, stored %d", id, derived[id], n)
		}
	}
	for id, n := range derived {
		if _, ok := stored[id]; !ok {
			t.Errorf("party %s has %d proposals but is absent from the stored receipt", id, n)
		}
	}
	// Co-signing means the sum exceeds the number of proposals. If it ever equals
	// it, attribution has collapsed to one party per proposal.
	sum := 0
	for _, n := range derived {
		sum += n
	}
	if sum <= len(Proposals()) {
		t.Errorf("per-party sum %d is not greater than %d proposals: co-signing was lost", sum, len(Proposals()))
	}
	t.Logf("%d proposals, %d party attributions across %d parties", len(Proposals()), sum, len(derived))
}

// A party with zero proposals would be a real finding, but it must not be confused
// with a party whose proposals failed to attribute. Every scored party appears here.
func TestEveryScoredPartyHasProposals(t *testing.T) {
	counts := ProposalsPerParty()
	for _, p := range Store.Parties {
		if counts[p.ID] == 0 {
			t.Errorf("party %s has no proposal in %s", p.ID, ProposalSession())
		}
	}
}

// The status code is the source's own, and the observed set is small. Asserting it
// catches a schema change that would otherwise render as an unknown code.
func TestProposalStatusCodesAreTheObservedSet(t *testing.T) {
	allowed := map[int]bool{1: true, 2: true, 3: true, 5: true}
	for _, p := range Proposals() {
		if p.StatusCode == nil {
			t.Errorf("%s has no status code", p.Reference)
			continue
		}
		if !allowed[*p.StatusCode] {
			t.Errorf("%s: unexpected status code %d (observed set is 1, 2, 3, 5)", p.Reference, *p.StatusCode)
		}
	}
}

func TestProposalsForPartyFilters(t *testing.T) {
	all := Proposals()
	got := ProposalsForParty("frp")
	if len(got) == 0 {
		t.Fatal("no proposals for frp")
	}
	if len(got) >= len(all) {
		t.Errorf("frp has %d of %d proposals: the filter did not filter", len(got), len(all))
	}
	for _, p := range got {
		found := false
		for _, proposer := range p.Proposers {
			if proposer.PartyID == "frp" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is attributed to frp but no proposer is frp", p.Reference)
		}
	}
	if len(ProposalsForParty("finnes-ikke")) != 0 {
		t.Error("a party that does not exist returned proposals")
	}
}

func TestProposalsCarryProvenance(t *testing.T) {
	name, api, human, retrieved, note := ProposalsSourceInfo()
	if name == "" || api == "" || human == "" || retrieved == "" {
		t.Errorf("incomplete provenance: %q %q %q %q", name, api, human, retrieved)
	}
	if note == "" {
		t.Error("no note: the attribution rule would be undocumented")
	}
	if ProposalSession() != "2026-2027, 2025-2026" {
		t.Errorf("session = %q, want %q", ProposalSession(), "2026-2027, 2025-2026")
	}
	sessions := ProposalSessions()
	if len(sessions) != 2 || sessions[0] != "2026-2027" || sessions[1] != "2025-2026" {
		t.Errorf("ProposalSessions() = %v, want [2026-2027 2025-2026]", sessions)
	}
}

func TestProposalsForPersonFiltersAndOrdersDeterministically(t *testing.T) {
	all := Proposals()
	counts := map[string]int{}
	sessionsFor := map[string]map[string]bool{}
	var targetID string
	for _, p := range all {
		seen := map[string]bool{}
		for _, pr := range p.Proposers {
			if pr.ID == "" || seen[pr.ID] {
				continue
			}
			seen[pr.ID] = true
			counts[pr.ID]++
			if sessionsFor[pr.ID] == nil {
				sessionsFor[pr.ID] = map[string]bool{}
			}
			sessionsFor[pr.ID][p.Session] = true
		}
	}
	for id, sessSet := range sessionsFor {
		if counts[id] >= 3 && sessSet["2026-2027"] && sessSet["2025-2026"] {
			targetID = id
			break
		}
	}
	if targetID == "" {
		t.Fatal("expected at least one proposer with proposals in both 2026-2027 and 2025-2026")
	}

	got := ProposalsForPerson(targetID)
	if len(got) != counts[targetID] {
		t.Fatalf("ProposalsForPerson(%s) returned %d proposals, want %d", targetID, len(got), counts[targetID])
	}
	if len(got) >= len(all) {
		t.Errorf("%s has %d of %d proposals: the filter did not filter", targetID, len(got), len(all))
	}
	if got[0].Session != "2026-2027" {
		t.Errorf("ProposalsForPerson(%s)[0].Session = %q, want 2026-2027 first", targetID, got[0].Session)
	}

	seenProps := map[string]bool{}
	for i, p := range got {
		if seenProps[p.ID] {
			t.Errorf("duplicate proposal %s returned for %s", p.ID, targetID)
		}
		seenProps[p.ID] = true
		found := false
		for _, pr := range p.Proposers {
			if pr.ID == targetID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s returned for %s, but proposer list does not include them", p.Reference, targetID)
		}
		if i > 0 && compareProposalsNewestFirst(p, got[i-1]) {
			t.Errorf("not ordered newest session/date/ID first at %d: %+v before %+v",
				i, got[i-1], p)
		}
	}

	again := ProposalsForPerson(targetID)
	if len(again) != len(got) {
		t.Fatalf("non-deterministic count across calls: %d vs %d", len(again), len(got))
	}
	for i := range got {
		if got[i].ID != again[i].ID {
			t.Fatalf("non-deterministic order at %d: %s vs %s", i, got[i].ID, again[i].ID)
		}
	}

	if none := ProposalsForPerson("FINNES-IKKE"); len(none) != 0 {
		t.Errorf("unknown person returned %d proposals", len(none))
	}
	if empty := ProposalsForPerson(""); len(empty) != 0 {
		t.Errorf("empty person ID returned %d proposals", len(empty))
	}
}
