package data

import (
	"strings"
	"testing"
)

func TestHearingsIndexIsNonEmptyAndNeverStoresTekst(t *testing.T) {
	raw := string(hearingsIndexJSON)
	if strings.Contains(raw, `"tekst"`) {
		t.Fatal(`internal/data/hearings/index.json contains forbidden "tekst" field`)
	}

	s := HearingsSummary()
	if s.Session == "" || s.GeneratedAt == "" {
		t.Errorf("HearingsSummary missing provenance: %+v", s)
	}
	if s.Hearings < 90 {
		t.Errorf("HearingsSummary().Hearings = %d, want >= 90", s.Hearings)
	}
	if s.HearingsWithSubmissions < 15 {
		t.Errorf("HearingsSummary().HearingsWithSubmissions = %d, want >= 15", s.HearingsWithSubmissions)
	}
	if s.Submissions < 1000 {
		t.Errorf("HearingsSummary().Submissions = %d, want >= 1000", s.Submissions)
	}
	if s.DistinctOrganisations < 500 {
		t.Errorf("HearingsSummary().DistinctOrganisations = %d, want >= 500", s.DistinctOrganisations)
	}
	if s.HearingsHTTP500NoData != 106 {
		t.Errorf("HearingsSummary().HearingsHTTP500NoData = %d, want 106", s.HearingsHTTP500NoData)
	}

	// Stored summary must reconcile against the derived counts from hearings[].
	stored := hearingsIndexDoc.Summary
	if stored.Hearings != s.Hearings {
		t.Errorf("stored summary.hearings = %d, derived %d", stored.Hearings, s.Hearings)
	}
	if stored.HearingsWithSubmissions != s.HearingsWithSubmissions {
		t.Errorf("stored summary.hearings_with_submissions = %d, derived %d", stored.HearingsWithSubmissions, s.HearingsWithSubmissions)
	}
	if stored.HearingsHTTP500NoData != s.HearingsHTTP500NoData {
		t.Errorf("stored summary.hearings_http_500_no_data = %d, derived %d", stored.HearingsHTTP500NoData, s.HearingsHTTP500NoData)
	}
	if stored.Submissions != s.Submissions {
		t.Errorf("stored summary.submissions = %d, derived %d", stored.Submissions, s.Submissions)
	}
	if stored.DistinctOrganisasjoner == nil || *stored.DistinctOrganisasjoner != s.DistinctOrganisations {
		t.Errorf("stored summary.distinct_organisasjoner = %v, want %d", stored.DistinctOrganisasjoner, s.DistinctOrganisations)
	}

	for _, h := range hearingsIndexDoc.Hearings {
		if h.HearingID <= 0 || h.Komite == "" || h.KomiteID == "" || h.SakTittel == "" {
			t.Errorf("incomplete hearing record: %+v", h)
		}
		if h.NSubmissions != len(h.Organisasjoner) {
			t.Errorf("hearing %d: n_submissions=%d, len(organisasjoner)=%d", h.HearingID, h.NSubmissions, len(h.Organisasjoner))
		}
	}
}

func TestTopHearingOrganisationsIsDeterministic(t *testing.T) {
	top10 := TopHearingOrganisations(10)
	if len(top10) != 10 {
		t.Fatalf("TopHearingOrganisations(10) returned %d entries, want 10", len(top10))
	}
	top50 := TopHearingOrganisations(50)
	if len(top50) != 50 {
		t.Fatalf("TopHearingOrganisations(50) returned %d entries, want 50", len(top50))
	}
	for i, org := range top50 {
		if org.Organisation == "" {
			t.Errorf("top50[%d] has empty Organisation", i)
		}
		if org.Hearings <= 0 || org.Submissions < org.Hearings {
			t.Errorf("top50[%d] (%s) invalid counts: hearings=%d submissions=%d", i, org.Organisation, org.Hearings, org.Submissions)
		}
		if i > 0 {
			prev := top50[i-1]
			if prev.Hearings < org.Hearings ||
				(prev.Hearings == org.Hearings && prev.Submissions < org.Submissions) ||
				(prev.Hearings == org.Hearings && prev.Submissions == org.Submissions && prev.Organisation >= org.Organisation) {
				t.Errorf("TopHearingOrganisations not deterministically sorted at %d: prev=%+v cur=%+v", i, prev, org)
			}
		}
		if i < 10 && top10[i] != org {
			t.Errorf("top10[%d] = %+v, top50[%d] = %+v", i, top10[i], i, org)
		}
	}

	if got := TopHearingOrganisations(0); len(got) != 0 {
		t.Errorf("TopHearingOrganisations(0) = %v, want empty", got)
	}
	if got := TopHearingOrganisations(-5); len(got) != 0 {
		t.Errorf("TopHearingOrganisations(-5) = %v, want empty", got)
	}
}

func TestHearingsForCommitteeAndTopOrganisationsForCommittee(t *testing.T) {
	stats := CommitteeHearingStats()
	if len(stats) < 10 {
		t.Fatalf("CommitteeHearingStats() returned %d committees, want >= 10", len(stats))
	}

	checkedWithSubs := 0
	for i, cs := range stats {
		if cs.KomiteID == "" || cs.Komite == "" {
			t.Errorf("CommitteeHearingStats[%d] missing id or name: %+v", i, cs)
		}
		if i > 0 {
			prev := stats[i-1]
			if prev.Hearings < cs.Hearings ||
				(prev.Hearings == cs.Hearings && prev.Submissions < cs.Submissions) ||
				(prev.Hearings == cs.Hearings && prev.Submissions == cs.Submissions && prev.KomiteID >= cs.KomiteID) {
				t.Errorf("CommitteeHearingStats not sorted at %d: prev=%+v cur=%+v", i, prev, cs)
			}
		}
		hs := HearingsForCommittee(cs.KomiteID)
		if len(hs) != cs.Hearings {
			t.Errorf("HearingsForCommittee(%q) len = %d, want %d", cs.KomiteID, len(hs), cs.Hearings)
		}
		for _, h := range hs {
			if h.KomiteID != cs.KomiteID {
				t.Errorf("HearingsForCommittee(%q) returned hearing with komite_id %q", cs.KomiteID, h.KomiteID)
			}
		}
		if cs.HearingsWithSubmissions > 0 {
			checkedWithSubs++
			top := TopOrganisationsForCommittee(cs.KomiteID, 5)
			if len(top) == 0 {
				t.Errorf("TopOrganisationsForCommittee(%q, 5) is empty despite %d submissions", cs.KomiteID, cs.Submissions)
			}
			for j, org := range top {
				if org.Organisation == "" || org.Hearings <= 0 || org.Submissions < org.Hearings {
					t.Errorf("committee %s top[%d] invalid: %+v", cs.KomiteID, j, org)
				}
				if j > 0 {
					prev := top[j-1]
					if prev.Hearings < org.Hearings ||
						(prev.Hearings == org.Hearings && prev.Submissions < org.Submissions) ||
						(prev.Hearings == org.Hearings && prev.Submissions == org.Submissions && prev.Organisation >= org.Organisation) {
						t.Errorf("committee %s top orgs not sorted at %d: prev=%+v cur=%+v", cs.KomiteID, j, prev, org)
					}
				}
			}
		}
	}
	if checkedWithSubs < 8 {
		t.Errorf("only %d committees had submissions, want >= 8", checkedWithSubs)
	}

	if got := HearingsForCommittee(""); len(got) != 0 {
		t.Errorf("HearingsForCommittee(empty) = %v, want empty", got)
	}
	if got := HearingsForCommittee("FINNES_IKKE"); len(got) != 0 {
		t.Errorf("HearingsForCommittee(FINNES_IKKE) = %v, want empty", got)
	}
	if got := TopOrganisationsForCommittee("FINNES_IKKE", 5); len(got) != 0 {
		t.Errorf("TopOrganisationsForCommittee(FINNES_IKKE) = %v, want empty", got)
	}
	if got := TopOrganisationsForCommittee("FINANS", 0); len(got) != 0 {
		t.Errorf("TopOrganisationsForCommittee(FINANS, 0) = %v, want empty", got)
	}
}

func TestHearingsOralProgramsAreCapturedWithoutLeakingTekstOrNames(t *testing.T) {
	s := HearingsSummary()
	if s.HearingsWithWritten != s.HearingsWithSubmissions {
		t.Errorf("HearingsWithWritten=%d != HearingsWithSubmissions=%d", s.HearingsWithWritten, s.HearingsWithSubmissions)
	}
	if s.DistinctOrgs != s.DistinctOrganisations || s.WrittenOrgs != s.DistinctOrganisations {
		t.Errorf("DistinctOrgs=%d WrittenOrgs=%d DistinctOrganisations=%d", s.DistinctOrgs, s.WrittenOrgs, s.DistinctOrganisations)
	}
	if s.FailedCount != s.HearingsHTTP500NoData {
		t.Errorf("FailedCount=%d != HearingsHTTP500NoData=%d", s.FailedCount, s.HearingsHTTP500NoData)
	}
	if s.HearingsWithOral < 15 || s.OralHearings != s.HearingsWithOral {
		t.Errorf("HearingsWithOral=%d OralHearings=%d, want >= 15", s.HearingsWithOral, s.OralHearings)
	}
	if s.OralAppearances < 1000 {
		t.Errorf("OralAppearances=%d, want >= 1000", s.OralAppearances)
	}
	if s.OralOrgs < 400 {
		t.Errorf("OralOrgs=%d, want >= 400", s.OralOrgs)
	}
	if s.CombinedOrgs < s.DistinctOrganisations {
		t.Errorf("CombinedOrgs=%d < written DistinctOrganisations=%d", s.CombinedOrgs, s.DistinctOrganisations)
	}
	if s.OralFailedCount != 0 {
		t.Errorf("OralFailedCount=%d, want 0", s.OralFailedCount)
	}

	stored := hearingsIndexDoc.Summary
	if stored.HearingsWithOral != s.HearingsWithOral {
		t.Errorf("stored hearings_with_oral=%d, derived=%d", stored.HearingsWithOral, s.HearingsWithOral)
	}
	if stored.OralAppearances != s.OralAppearances {
		t.Errorf("stored oral_appearances=%d, derived=%d", stored.OralAppearances, s.OralAppearances)
	}
	if stored.DistinctOralOrgs != s.OralOrgs {
		t.Errorf("stored distinct_oral_organisasjoner=%d, derived=%d", stored.DistinctOralOrgs, s.OralOrgs)
	}
	if stored.DistinctAllOrgs != s.CombinedOrgs {
		t.Errorf("stored distinct_all_organisasjoner=%d, derived=%d", stored.DistinctAllOrgs, s.CombinedOrgs)
	}

	var foundFinans bool
	var foundNHO bool
	for _, h := range HearingsForCommittee("FINANS") {
		if h.HearingID != 10005954 {
			continue
		}
		foundFinans = true
		if h.NOral < 40 || h.NOral != len(h.OralOrganisations) {
			t.Errorf("FINANS 10005954 n_oral=%d len=%d, want >= 40", h.NOral, len(h.OralOrganisations))
		}
		for _, o := range h.OralOrganisations {
			if o.Organisation == "NÆRINGSLIVETS HOVEDORGANISASJON (NHO)" {
				foundNHO = true
			}
			for _, leaked := range []string{";", "Per Øyvind", "Langeland", "Pause", "Felles spørsmålsrunde", "Bisitter"} {
				if strings.Contains(o.Organisation, leaked) {
					t.Errorf("FINANS 10005954 oral org %q leaked %q", o.Organisation, leaked)
				}
			}
		}
	}
	if !foundFinans {
		t.Fatal("FINANS hearing 10005954 missing")
	}
	if !foundNHO {
		t.Error(`FINANS 10005954 missing oral org "NÆRINGSLIVETS HOVEDORGANISASJON (NHO)"`)
	}

	forbiddenOralSubstrings := []string{
		"forsvarssjef",
		"general eirik",
		"eirik johan kristoffersen",
		"statsråd",
		"minister",
		";",
		"v/",
		"pause",
		"felles spørsmålsrunde",
		"har meldt forfall",
		"møter ikke",
		"bisitter",
		"tidl.",
		"tidligere ",
		"generalmajor",
		"generalløytnant",
		"admiral ",
		"riksrevisor ",
		"politimester ",
		"sivilombud ",
		"professor ",
		"førsteamanuensis ",
		"dr. ",
		"privatperson",
		"høyesterettsjustitiarius",
	}
	checkOralOrg := func(scope, org string) {
		low := strings.ToLower(org)
		if org == "" {
			t.Errorf("%s has empty oral org", scope)
			return
		}
		for _, bad := range forbiddenOralSubstrings {
			if strings.Contains(low, bad) {
				t.Errorf("%s oral org %q leaked forbidden token %q", scope, org, bad)
			}
		}
	}

	for _, h := range hearingsIndexDoc.Hearings {
		if h.NOral != len(h.OralOrganisations) {
			t.Errorf("hearing %d: n_oral=%d != len(oral_organisations)=%d", h.HearingID, h.NOral, len(h.OralOrganisations))
		}
		for _, o := range h.OralOrganisations {
			checkOralOrg("hearing", o.Organisation)
		}
	}
	for _, o := range hearingsIndexDoc.TopOralOrganisasjoner {
		checkOralOrg("top_oral_organisasjoner", o.Organisation)
	}
	for _, c := range hearingsIndexDoc.Committees {
		for _, o := range c.TopOralOrgs {
			checkOralOrg("committee:"+c.KomiteID, o.Organisation)
		}
	}
	for _, c := range CommitteeHearingStats() {
		for _, o := range c.TopOralOrgs {
			checkOralOrg("CommitteeHearingStats:"+c.KomiteID, o.Organisation)
		}
	}
}

func TestTopHearingOrganisationsWithModeIsDeterministic(t *testing.T) {
	if got := TopHearingOrganisationsWithMode("all", 0); len(got) != 0 {
		t.Errorf("TopHearingOrganisationsWithMode(all, 0) = %v, want empty", got)
	}
	if got := TopHearingOrganisationsWithMode("unknown", 10); len(got) != 0 {
		t.Errorf("TopHearingOrganisationsWithMode(unknown, 10) = %v, want empty", got)
	}

	written := TopHearingOrganisationsWithMode("written", 10)
	if len(written) != 10 {
		t.Fatalf("written len = %d, want 10", len(written))
	}
	for _, o := range written {
		if o.WrittenCount <= 0 || o.WrittenHearings <= 0 || o.HearingCount != o.WrittenHearings {
			t.Errorf("invalid written mode entry: %+v", o)
		}
	}

	oral := TopHearingOrganisationsWithMode("oral", 10)
	if len(oral) != 10 {
		t.Fatalf("oral len = %d, want 10", len(oral))
	}
	for _, o := range oral {
		if o.OralCount <= 0 || o.OralHearings <= 0 || o.HearingCount != o.OralHearings || len(o.Committees) == 0 {
			t.Errorf("invalid oral mode entry: %+v", o)
		}
	}

	combined := TopHearingOrganisationsWithMode("all", 25)
	if len(combined) != 25 {
		t.Fatalf("all len = %d, want 25", len(combined))
	}
	for i, o := range combined {
		if o.Organisation == "" || o.HearingCount <= 0 || (o.WrittenCount+o.OralCount) < o.HearingCount || len(o.Committees) == 0 {
			t.Errorf("combined[%d] invalid: %+v", i, o)
		}
		if i > 0 {
			prev := combined[i-1]
			prevTot := prev.WrittenCount + prev.OralCount
			curTot := o.WrittenCount + o.OralCount
			if prev.HearingCount < o.HearingCount ||
				(prev.HearingCount == o.HearingCount && prevTot < curTot) ||
				(prev.HearingCount == o.HearingCount && prevTot == curTot && prev.Organisation >= o.Organisation) {
				t.Errorf("combined not deterministically sorted at %d: prev=%+v cur=%+v", i, prev, o)
			}
		}
	}
}
