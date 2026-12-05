package data

import "testing"

// TestAllEmbeddedIndexesUseCanonicalPartyIDs enforces one canonical party-ID
// vocabulary across every embedded dataset and generated index in package data.
//
// Background: internal/data/content/parties/ defines "rodt" (short "R"), while
// Stortinget's own exports and budget innstillinger spell Rødt as "R" / "r".
// When a generator or index leaks "r" instead of "rodt", lookups against
// Store.Party(id) miss, party dot/seat CSS class lookups break, and
// seat/budget orderings place Rødt as an unknown party.
func TestAllEmbeddedIndexesUseCanonicalPartyIDs(t *testing.T) {
	if got := len(Store.Parties); got != 9 {
		t.Fatalf("Store.Parties has %d parties, want 9", got)
	}
	if _, ok := Store.Party("rodt"); !ok {
		t.Fatal(`canonical Store.Party("rodt") is missing`)
	}
	if _, ok := Store.Party("r"); ok {
		t.Fatal(`non-canonical "r" must never exist in Store.Party`)
	}

	requireCanonical := func(loc, id string) {
		t.Helper()
		if id == "" {
			t.Errorf("%s: empty party ID", loc)
			return
		}
		if _, ok := Store.Party(id); !ok {
			t.Errorf("%s: non-canonical or unknown party ID %q (must exist in Store.Party)", loc, id)
		}
	}

	// 1. Storting index (representatives, derived SeatCounts, and party-name map).
	if len(stortingIndexDoc.Parties) == 0 {
		t.Fatal("stortingIndexDoc.Parties is empty")
	}
	for name, id := range stortingIndexDoc.Parties {
		requireCanonical("stortingIndexDoc.Parties["+name+"]", id)
	}
	for _, rep := range Representatives() {
		requireCanonical("Representatives("+rep.ID+")", rep.PartyID)
	}
	seatCounts := SeatCounts()
	if len(seatCounts) == 0 {
		t.Fatal("SeatCounts() is empty")
	}
	for id := range seatCounts {
		requireCanonical("SeatCounts", id)
	}

	// 2. Proposals index (proposers, derived ProposalsPerParty, and stored maps).
	proposals := Proposals()
	if len(proposals) == 0 {
		t.Fatal("Proposals() is empty")
	}
	for name, id := range proposalsIndexDoc.Parties {
		requireCanonical("proposalsIndexDoc.Parties["+name+"]", id)
	}
	for id := range proposalsIndexDoc.ProposalsPerParty {
		requireCanonical("proposalsIndexDoc.ProposalsPerParty", id)
	}
	for _, id := range proposalsIndexDoc.ScoredPartiesWithoutProposal {
		requireCanonical("proposalsIndexDoc.ScoredPartiesWithoutProposal", id)
	}
	unscoredProposals := UnscoredParties()
	for _, p := range proposals {
		for _, pr := range p.Proposers {
			// Empty PartyID is explicitly documented in proposals.go for
			// non-scored parties (e.g. Pasientfokus), tracked in UnscoredParties.
			if pr.PartyID == "" {
				if _, ok := unscoredProposals[pr.PartyName]; !ok {
					t.Errorf("Proposals(%s): proposer %q has empty PartyID without UnscoredParties entry", p.Reference, pr.PartyName)
				}
				continue
			}
			requireCanonical("Proposals("+p.Reference+"/"+pr.ID+")", pr.PartyID)
		}
	}
	for id := range ProposalsPerParty() {
		requireCanonical("ProposalsPerParty", id)
	}

	// 3. Party budgets (Columns, Forlik member lists, and PartyAreas).
	budgets := PartyBudgets()
	if len(budgets) == 0 {
		t.Fatal("PartyBudgets() is empty")
	}
	for _, tb := range budgets {
		for k, col := range tb.Columns {
			switch col.Kind {
			case "government":
				if col.Party != "" || len(col.Parties) != 0 {
					t.Errorf("PartyBudgets(area=%d col=%s): government column unexpectedly carries party metadata (%q, %v)",
						tb.Area, k, col.Party, col.Parties)
				}
			case "party":
				requireCanonical("PartyBudgets.Columns.Party", col.Party)
			case "forlik":
				if col.Party != "" {
					t.Errorf("PartyBudgets(area=%d col=%s): forlik column unexpectedly sets single Party %q",
						tb.Area, k, col.Party)
				}
				for _, pid := range col.Parties {
					requireCanonical("PartyBudgets.Columns.Parties", pid)
				}
			default:
				t.Errorf("PartyBudgets(area=%d col=%s): unknown column kind %q", tb.Area, k, col.Kind)
			}
		}
	}
	for id := range PartyAreas() {
		requireCanonical("PartyAreas", id)
	}

	// 4. Finance & Partiloven register.
	if len(financeIndexDoc.Parties) == 0 {
		t.Fatal("financeIndexDoc.Parties is empty")
	}
	for id := range financeIndexDoc.Parties {
		requireCanonical("financeIndexDoc.Parties", id)
	}
	finances := PartyFinances()
	if len(finances) == 0 {
		t.Fatal("PartyFinances() is empty")
	}
	for _, r := range finances {
		requireCanonical("PartyFinances("+r.Year+")", r.Party)
	}
	regParties := RegisterParties()
	if len(regParties) == 0 {
		t.Fatal("RegisterParties() is empty")
	}
	for _, rp := range regParties {
		// Empty PartyID is explicitly documented in finance.go for minor/unscored
		// lists kept so the statutory register total still reconciles.
		if rp.PartyID == "" {
			continue
		}
		requireCanonical("RegisterParties("+rp.Name+")", rp.PartyID)
	}
	for _, id := range financeIndexDoc.Register.MissingScoredParties {
		requireCanonical("financeIndexDoc.Register.MissingScoredParties", id)
	}

	// 5. Votes index (Votes().Parties, CodedParties, and UnmappedParties).
	votes := Votes()
	if len(votes) == 0 {
		t.Fatal("Votes() is empty")
	}
	// UnmappedParties holds API IDs strictly outside the nine scored parties
	// (currently Pasientfokus "PF" and independent "Uav"). Notice "R"/"r" is
	// explicitly excluded so Rødt can never slip into unmapped instead of "rodt".
	allowedUnmappedVoteAPIIDs := map[string]bool{
		"PF":  true,
		"Uav": true,
	}
	for _, v := range votes {
		for id := range v.Parties {
			requireCanonical("Votes.Parties", id)
		}
		for _, id := range v.CodedParties {
			requireCanonical("Votes.CodedParties", id)
		}
		for apiID := range v.UnmappedParties {
			if !allowedUnmappedVoteAPIIDs[apiID] {
				t.Errorf("Votes(votering=%d).UnmappedParties: unexpected non-canonical API key %q", v.VoteringID, apiID)
			}
		}
	}

	// 6. Per-person vote index (PersonVoteSummary().Persons).
	pv := PersonVoteSummary()
	if len(pv.Persons) == 0 {
		t.Fatal("PersonVoteSummary().Persons is empty")
	}
	// Historical non-scored party IDs genuinely present in persons.json:
	// "pf" is Pasientfokus (Irene Ojala, 2021-2025). "r" is never allowed.
	allowedNonScoredPersonParties := map[string]bool{
		"pf": true,
	}
	for personID, rec := range pv.Persons {
		if rec.Party == "" {
			t.Errorf("PersonVoteSummary.Persons[%s]: empty party", personID)
			continue
		}
		if _, ok := Store.Party(rec.Party); ok {
			continue
		}
		if allowedNonScoredPersonParties[rec.Party] {
			continue
		}
		t.Errorf("PersonVoteSummary.Persons[%s]: non-canonical or unknown party %q", personID, rec.Party)
	}

	// 7. Remaining embedded datasets in package data (content, government, people, coding review).
	for _, prog := range Store.Programs {
		requireCanonical("Store.Programs", prog.ID)
	}
	for _, ev := range Store.Evidence {
		if ev.PartyID != "" {
			requireCanonical("Store.Evidence("+ev.ID+")", ev.PartyID)
		}
	}
	for _, person := range People() {
		if person.PartyID != "" {
			requireCanonical("People("+person.ID+")", person.PartyID)
		}
	}
	for _, gp := range GovernmentPeriods() {
		for _, id := range gp.Parties {
			requireCanonical("GovernmentPeriods("+gp.Period+")", id)
		}
	}
	for _, m := range Ministers() {
		if m.Party != "" {
			requireCanonical("Ministers("+m.Minister+")", m.Party)
		}
	}
	for _, pkt := range CodingReviewData().Packets {
		requireCanonical("CodingReviewData.Packets("+pkt.PacketID+")", pkt.PartyID)
	}
}
