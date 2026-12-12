package data

import (
	"strings"
	"testing"
)

func TestInfluenceDisclaimerIsNeutralAndNonSpeculative(t *testing.T) {
	if strings.TrimSpace(InfluenceDisclaimer) == "" {
		t.Fatal("InfluenceDisclaimer must not be empty")
	}
	lower := strings.ToLower(InfluenceDisclaimer)
	for _, want := range []string{"offentlige", "ikke", "habilitet"} {
		if !strings.Contains(lower, want) {
			t.Errorf("InfluenceDisclaimer missing neutral framing keyword %q: %q", want, InfluenceDisclaimer)
		}
	}
	for _, banned := range []string{"korrupt", "bestikkelse", "illojal", "skjult motiv", "kjøpt og betalt"} {
		if strings.Contains(lower, banned) {
			t.Errorf("InfluenceDisclaimer contains speculative/accusatory phrase %q: %q", banned, InfluenceDisclaimer)
		}
	}
}

func TestNormalizeOrgNamePositiveAndNegativeCollisions(t *testing.T) {
	positivePairs := [][2]string{
		{"Landsorganisasjonen i Norge", "  landsorganisasjonen   i   norge "},
		{"Landsorganisasjonen i Norge (LO)", "Landsorganisasjonen i Norge"},
		{"LANDSORGANISASJONEN I NORGE (LO)", "Landsorganisasjonen i Norge"},
		{"Landsorganisasjonen i Norge, LO", "Landsorganisasjonen i Norge"},
		{"Nordland Fylkeskommune", "Nordland fylkeskommune"},
		{"Næringslivets Hovedorganisasjon (NHO)", "NÆRINGSLIVETS HOVEDORGANISASJON (NHO)"},
	}
	for _, pair := range positivePairs {
		a, b := normalizeInfluenceOrgName(pair[0]), normalizeInfluenceOrgName(pair[1])
		if a == "" || a != b {
			t.Errorf("normalizeInfluenceOrgName(%q)=%q != normalizeInfluenceOrgName(%q)=%q", pair[0], a, pair[1], b)
		}
	}

	negativePairs := [][2]string{
		{"LO", "Oslo"},
		{"LO", "Landsorganisasjonen i Norge"},
		{"LO", "Lokal"},
		{"AS", "Pactum AS"},
		{"AS", "Canica AS"},
		{"R", "Redd Barna"},
		{"Norsk", "Norsk Industri"},
		{"Sparebank", "Sparebank 1"},
		{"Pactum", "Pactum AS"},
		{"Pactum Sigma AS", "Pactum Theta AS"},
		{"FO (Fellesorganisasjonen)", "FO"},
	}
	for _, pair := range negativePairs {
		a, b := normalizeInfluenceOrgName(pair[0]), normalizeInfluenceOrgName(pair[1])
		if a == b {
			t.Errorf("FALSE COLLISION: normalizeInfluenceOrgName(%q) == normalizeInfluenceOrgName(%q) == %q", pair[0], pair[1], a)
		}
	}
}

func TestDonorHearingOverlapsFindsRealOverlapsDeterministically(t *testing.T) {
	overlaps := DonorHearingOverlaps()
	if len(overlaps) < 5 {
		t.Fatalf("DonorHearingOverlaps() len = %d, want >= 5", len(overlaps))
	}

	byNorm := map[string]DonorHearingOverlap{}
	for i, o := range overlaps {
		if o.OrgName == "" || o.NormalizedName == "" {
			t.Errorf("overlap[%d] missing name: %+v", i, o)
		}
		if o.TotalDonated <= 0 {
			t.Errorf("overlap %q has non-positive TotalDonated=%d", o.OrgName, o.TotalDonated)
		}
		if len(o.DonorParties) == 0 || len(o.DonorYears) == 0 {
			t.Errorf("overlap %q missing donor parties or years: %+v", o.OrgName, o)
		}
		var partySum int64
		for _, dp := range o.DonorParties {
			if dp.PartyID == "" || dp.Amount <= 0 {
				t.Errorf("overlap %q invalid DonorPartyAmount: %+v", o.OrgName, dp)
			}
			partySum += dp.Amount
		}
		if partySum != o.TotalDonated {
			t.Errorf("overlap %q partySum=%d != TotalDonated=%d", o.OrgName, partySum, o.TotalDonated)
		}
		if o.HearingCount <= 0 || (o.WrittenCount+o.OralCount) < o.HearingCount || len(o.Committees) == 0 {
			t.Errorf("overlap %q invalid hearing counts: %+v", o.OrgName, o)
		}
		if i > 0 {
			prev := overlaps[i-1]
			if prev.TotalDonated < o.TotalDonated ||
				(prev.TotalDonated == o.TotalDonated && prev.HearingCount < o.HearingCount) ||
				(prev.TotalDonated == o.TotalDonated && prev.HearingCount == o.HearingCount && prev.OrgName >= o.OrgName) {
				t.Errorf("DonorHearingOverlaps not sorted at %d: prev=%+v cur=%+v", i, prev, o)
			}
		}
		byNorm[o.NormalizedName] = o
	}

	for _, want := range []string{
		"landsorganisasjonen i norge",
		"fagforbundet",
		"fellesforbundet",
	} {
		o, ok := byNorm[want]
		if !ok {
			t.Errorf("DonorHearingOverlaps missing %q", want)
			continue
		}
		if o.WrittenCount == 0 && o.OralCount == 0 {
			t.Errorf("overlap %q has zero written and zero oral appearances", want)
		}
	}

	lo := byNorm["landsorganisasjonen i norge"]
	if lo.WrittenCount == 0 || lo.OralCount == 0 {
		t.Errorf("Landsorganisasjonen i Norge expected both written and oral appearances, got written=%d oral=%d",
			lo.WrittenCount, lo.OralCount)
	}

	centralOnly := DonorHearingOverlapsWithOptions(false)
	if len(centralOnly) > len(overlaps) {
		t.Errorf("central-only overlaps (%d) > all-level overlaps (%d)", len(centralOnly), len(overlaps))
	}
}

func TestPersonCrossRegisterMatchesFindsExpectedAndBlocksFalsePositives(t *testing.T) {
	if got := PersonCrossRegisterMatches(""); len(got) != 0 {
		t.Errorf("PersonCrossRegisterMatches(empty) = %v, want empty", got)
	}
	if got := PersonCrossRegisterMatches("UKJENT99"); len(got) != 0 {
		t.Errorf("PersonCrossRegisterMatches(UKJENT99) = %v, want empty", got)
	}

	// NA (Nikolai Astrup) -> Pactum Sigma AS & Pactum Theta AS (donors).
	naMatches := PersonCrossRegisterMatches("NA")
	seenNA := map[string]PersonRegisterMatch{}
	for _, m := range naMatches {
		if m.Role == "stortingsrepresentant" || m.OrgName == "Stortinget" {
			t.Errorf("NA unexpectedly matched stortingsrepresentant/Stortinget: %+v", m)
		}
		seenNA[m.NormalizedName] = m
	}
	for _, want := range []string{"pactum sigma as", "pactum theta as"} {
		m, ok := seenNA[want]
		if !ok {
			t.Errorf("NA matches missing %q (got %+v)", want, naMatches)
			continue
		}
		if !m.MatchedDonor || m.TotalDonated <= 0 || len(m.DonorParties) == 0 {
			t.Errorf("NA match %q invalid donor fields: %+v", want, m)
		}
	}

	// ABIR (Abid Raja) -> Redd Barna with SameCommittee == true.
	abirMatches := PersonCrossRegisterMatches("ABIR")
	var foundReddBarna bool
	for _, m := range abirMatches {
		if m.NormalizedName == "redd barna" {
			foundReddBarna = true
			if !m.MatchedHearing || !m.SameCommittee || len(m.SharedCommittees) == 0 {
				t.Errorf("ABIR Redd Barna expected MatchedHearing && SameCommittee, got %+v", m)
			}
		}
	}
	if !foundReddBarna {
		t.Errorf("ABIR matches missing Redd Barna (got %+v)", abirMatches)
	}

	// BLA (Bjørn Larsen) -> Nordland Fylkeskommune with SameCommittee == true (KOMMFORV).
	blaMatches := PersonCrossRegisterMatches("BLA")
	var foundNordland bool
	for _, m := range blaMatches {
		if m.NormalizedName == "nordland fylkeskommune" {
			foundNordland = true
			if !m.MatchedHearing || !m.SameCommittee || len(m.SharedCommittees) == 0 {
				t.Errorf("BLA Nordland Fylkeskommune expected MatchedHearing && SameCommittee, got %+v", m)
			}
		}
	}
	if !foundNordland {
		t.Errorf("BLA matches missing Nordland Fylkeskommune (got %+v)", blaMatches)
	}

	// AllPersonCrossRegisterMatches must be non-empty, valid, and deterministically sorted.
	all := AllPersonCrossRegisterMatches()
	if len(all) < 5 {
		t.Fatalf("AllPersonCrossRegisterMatches() len = %d, want >= 5", len(all))
	}
	for i, m := range all {
		if m.PersonID == "" || m.PersonName == "" || m.OrgName == "" {
			t.Errorf("all[%d] missing identity: %+v", i, m)
		}
		if !m.MatchedDonor && !m.MatchedHearing {
			t.Errorf("all[%d] has neither donor nor hearing match: %+v", i, m)
		}
		if m.Role == "stortingsrepresentant" {
			t.Errorf("all[%d] leaked stortingsrepresentant role: %+v", i, m)
		}
		if m.SameCommittee && len(m.SharedCommittees) == 0 {
			t.Errorf("all[%d] SameCommittee=true without SharedCommittees: %+v", i, m)
		}
		if i > 0 {
			prev := all[i-1]
			if prev.PersonID == m.PersonID && prev.OrgName == m.OrgName && prev.Role == m.Role {
				t.Errorf("duplicate match at %d: %+v", i, m)
			}
		}
	}

	// End-to-end partial-word / short-acronym negative guards against real data + synthetic maps.
	donors := indexDonorsByOrg(true)
	hearings := indexHearingsByOrg()
	probe := Person{
		ID:   "NEG",
		Name: "Negative, Test",
		Roles: []PersonRole{
			{Role: "verv", Organisation: "Norsk"},
			{Role: "verv", Organisation: "Sparebank"},
			{Role: "verv", Organisation: "AS"},
			{Role: "verv", Organisation: "R"},
		},
	}
	if got := matchesForPerson(probe, donors, hearings); len(got) != 0 {
		t.Errorf("partial/acronym roles falsely matched real registers: %+v", got)
	}

	synthDonors := map[string]*influenceDonorAgg{
		normalizeInfluenceOrgName("Landsorganisasjonen i Norge"): {displayName: "Landsorganisasjonen i Norge"},
		normalizeInfluenceOrgName("Oslo Kommune"):                {displayName: "Oslo Kommune"},
	}
	synthHearings := map[string]*influenceHearingAgg{
		normalizeInfluenceOrgName("Landsorganisasjonen i Norge (LO)"): {displayName: "Landsorganisasjonen i Norge (LO)"},
		normalizeInfluenceOrgName("Oslo"):                             {displayName: "Oslo"},
	}
	loProbe := Person{
		ID:   "NEG_LO",
		Name: "Negative LO",
		Roles: []PersonRole{
			{Role: "verv", Organisation: "LO"},
		},
	}
	if got := matchesForPerson(loProbe, synthDonors, synthHearings); len(got) != 0 {
		t.Errorf(`short acronym "LO" must NEVER match "Landsorganisasjonen i Norge" or "Oslo", got %+v`, got)
	}

	summary := NotableCrossRegisterSummary()
	if summary.DonorHearingOverlapCount != len(DonorHearingOverlaps()) {
		t.Errorf("summary.DonorHearingOverlapCount=%d != len(DonorHearingOverlaps)=%d",
			summary.DonorHearingOverlapCount, len(DonorHearingOverlaps()))
	}
	if summary.PersonMatchCount != len(all) {
		t.Errorf("summary.PersonMatchCount=%d != len(all)=%d", summary.PersonMatchCount, len(all))
	}
	if summary.SameCommitteeMatchCount < 2 {
		t.Errorf("summary.SameCommitteeMatchCount=%d, want >= 2 (ABIR + BLA)", summary.SameCommitteeMatchCount)
	}
	if summary.Disclaimer != InfluenceDisclaimer {
		t.Error("summary.Disclaimer != InfluenceDisclaimer")
	}
	t.Logf("cross-register summary: donor-hearing overlaps=%d (central-only=%d), person matches=%d across %d MPs (same-committee=%d)",
		summary.DonorHearingOverlapCount, len(DonorHearingOverlapsWithOptions(false)),
		summary.PersonMatchCount, summary.PersonCountWithMatches, summary.SameCommitteeMatchCount)
}
