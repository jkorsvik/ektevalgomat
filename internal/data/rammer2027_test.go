package data

import (
	"strings"
	"testing"
)

func TestBudgetFrames2027CoversAll22AreasAndOfficialNames(t *testing.T) {
	f := BudgetFrames2027Data()
	if f.Year != 2027 {
		t.Fatalf("Year = %d, want 2027", f.Year)
	}
	if f.Session != "2026-2027" {
		t.Fatalf("Session = %q, want 2026-2027", f.Session)
	}
	if len(f.Areas) != 22 {
		t.Fatalf("len(Areas) = %d, want 22", len(f.Areas))
	}
	for i, a := range f.Areas {
		wantArea := i + 1
		if a.Area != wantArea {
			t.Errorf("Areas[%d].Area = %d, want %d", i, a.Area, wantArea)
		}
		if strings.TrimSpace(a.Name) == "" {
			t.Errorf("area %d has empty Name", a.Area)
		}
		if strings.TrimSpace(a.Committee) == "" {
			t.Errorf("area %d has empty Committee", a.Area)
		}
		if got := RammeAreaName(a.Area); got != a.Name {
			t.Errorf("RammeAreaName(%d) = %q, want %q", a.Area, got, a.Name)
		}
	}
	if got := RammeAreaName(0); got != "" {
		t.Errorf("RammeAreaName(0) = %q, want empty", got)
	}
	if got := RammeAreaName(23); got != "" {
		t.Errorf("RammeAreaName(23) = %q, want empty", got)
	}
}

func TestBudgetFrames2027ExactKroneArithmetic(t *testing.T) {
	f := BudgetFrames2027Data()
	wantCols := []string{"prop1s", "vedtatt", "forlik", "frp", "h", "sv", "mdg", "krf", "v"}
	if len(f.Columns) != len(wantCols) {
		t.Fatalf("len(Columns) = %d, want %d", len(f.Columns), len(wantCols))
	}
	for i, wantKey := range wantCols {
		if f.Columns[i].Key != wantKey {
			t.Errorf("Columns[%d].Key = %q, want %q", i, f.Columns[i].Key, wantKey)
		}
	}

	var sumProp1s int64
	for _, a := range f.Areas {
		sumProp1s += a.Prop1sKr
	}
	if sumProp1s != f.Totals.Prop1sKr {
		t.Fatalf("Prop. 1 S sum across 22 areas = %d, totals = %d", sumProp1s, f.Totals.Prop1sKr)
	}

	for _, col := range f.Columns {
		var sumAmt, sumChg int64
		for _, a := range f.Areas {
			val, ok := a.Values[col.Key]
			if !ok {
				t.Fatalf("area %d missing column %q", a.Area, col.Key)
			}
			if wantChg := val.AmountKr - a.Prop1sKr; val.ChangeKr != wantChg {
				t.Errorf("area %d col %q: ChangeKr = %d, want AmountKr(%d) - Prop1sKr(%d) = %d",
					a.Area, col.Key, val.ChangeKr, val.AmountKr, a.Prop1sKr, wantChg)
			}
			sumAmt += val.AmountKr
			sumChg += val.ChangeKr
		}
		tot, ok := f.Totals.Values[col.Key]
		if !ok {
			t.Fatalf("totals missing column %q", col.Key)
		}
		if sumAmt != tot.AmountKr {
			t.Errorf("col %q: sum(AmountKr) = %d, want Totals.AmountKr = %d", col.Key, sumAmt, tot.AmountKr)
		}
		if sumChg != tot.ChangeKr {
			t.Errorf("col %q: sum(ChangeKr) = %d, want Totals.ChangeKr = %d", col.Key, sumChg, tot.ChangeKr)
		}
		if wantTotChg := tot.AmountKr - f.Totals.Prop1sKr; tot.ChangeKr != wantTotChg {
			t.Errorf("col %q totals: ChangeKr = %d, want %d", col.Key, tot.ChangeKr, wantTotChg)
		}
	}

	// Spot-check exact official totals from Forslag nr. 84 and Prop. 1 S.
	if got := f.Totals.Values["prop1s"].AmountKr; got != -6_685_912_000 {
		t.Errorf("Prop. 1 S total = %d, want -6685912000", got)
	}
	if got := f.Totals.Values["vedtatt"].AmountKr; got != 5_349_437_000 {
		t.Errorf("Vedtatt total = %d, want 5349437000", got)
	}
	if got := f.Totals.Values["vedtatt"].ChangeKr; got != 12_035_349_000 {
		t.Errorf("Vedtatt change = %d, want 12035349000", got)
	}
}

func TestBudgetFrames2027CanonicalPartyIDsAndVoteTally(t *testing.T) {
	ds := Store
	f := BudgetFrames2027Data()

	checkParty := func(where, pid string) {
		t.Helper()
		if pid == "r" {
			t.Errorf("%s uses non-canonical party ID %q; must be \"rodt\"", where, pid)
			return
		}
		if _, ok := ds.Party(pid); !ok {
			t.Errorf("%s party ID %q does not resolve in Dataset.Party()", where, pid)
		}
	}

	for _, col := range f.Columns {
		if col.Party != "" {
			checkParty("column "+col.Key, col.Party)
		}
		for _, pid := range col.Parties {
			checkParty("column "+col.Key+" parties", pid)
		}
	}

	if f.Vote.SakID != 200449 || f.Vote.VoteringID != 28829 || !f.Vote.Adopted {
		t.Fatalf("unexpected vote metadata: %+v", f.Vote)
	}
	var sumFor, sumMot, sumAbs int
	seen := map[string]bool{}
	for _, vp := range f.Vote.Parties {
		checkParty("vote.parties", vp.Party)
		seen[vp.Party] = true
		sumFor += vp.For
		sumMot += vp.Mot
		sumAbs += vp.IkkeTilstede
	}
	if len(seen) != 9 {
		t.Errorf("vote breakdown covers %d parties, want 9", len(seen))
	}
	if sumFor != 52 || f.Vote.For != 52 {
		t.Errorf("FOR tally = %d (header %d), want 52", sumFor, f.Vote.For)
	}
	if sumMot != 49 || f.Vote.Mot != 49 {
		t.Errorf("MOT tally = %d (header %d), want 49", sumMot, f.Vote.Mot)
	}
	if sumAbs != f.Vote.IkkeTilstede {
		t.Errorf("ikke_tilstede sum = %d, header = %d", sumAbs, f.Vote.IkkeTilstede)
	}

	if len(f.AdoptedProposals) != 8 {
		t.Fatalf("len(AdoptedProposals) = %d, want 8 (Forslag 76..83)", len(f.AdoptedProposals))
	}
	for _, p := range f.AdoptedProposals {
		for _, pid := range p.Parties {
			checkParty("adopted_proposal", pid)
		}
	}
}

func TestRammevedtakBudgetStageAccepted(t *testing.T) {
	if !ValidBudgetStage("rammevedtak") {
		t.Errorf("ValidBudgetStage(%q) = false, want true", "rammevedtak")
	}
}
