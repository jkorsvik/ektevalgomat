package scoring

import (
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func TestComputeCellEmptyIsHonestlyEmpty(t *testing.T) {
	// Use a deliberately empty, isolated dataset rather than a real
	// statement/party pair from data.Store — every real cell gets
	// filled in eventually as evidence-gathering continues, and this
	// test must keep verifying "no evidence" behavior forever, not
	// just until someone documents utsagn-05/ap (which happened
	// 2026-09-24). The cell must say so plainly — never silently
	// score it as if a neutral position had been documented.
	empty := &data.Dataset{}
	cell := ComputeCell(empty, "utsagn-does-not-exist", "party-does-not-exist")
	if cell.PartyPosition != nil {
		t.Errorf("PartyPosition = %v, want nil", *cell.PartyPosition)
	}
	if cell.Evidensstyrke != "Ingen evidens innhentet ennå" {
		t.Errorf("Evidensstyrke = %q, want the explicit empty label", cell.Evidensstyrke)
	}
	if _, ok := cell.SaksmatchPercent(2); ok {
		t.Error("SaksmatchPercent should report ok=false when no position is coded")
	}
}

func TestSaksmatchPercentMath(t *testing.T) {
	two := 2
	cell := Cell{PartyPosition: &two}

	tests := []struct {
		userAnswer int
		wantPct    int
	}{
		{userAnswer: 2, wantPct: 100}, // exact match
		{userAnswer: -2, wantPct: 0},  // maximum disagreement on a -2..+2 scale
		{userAnswer: 0, wantPct: 50},  // halfway
	}
	for _, tt := range tests {
		pct, ok := cell.SaksmatchPercent(tt.userAnswer)
		if !ok {
			t.Fatalf("SaksmatchPercent(%d): ok=false, want true", tt.userAnswer)
		}
		if pct != tt.wantPct {
			t.Errorf("SaksmatchPercent(%d) = %d, want %d", tt.userAnswer, pct, tt.wantPct)
		}
	}
}

func TestPositionLabelNeverPrintsAPointerAddress(t *testing.T) {
	if got := PositionLabel(nil); got != "Ikke vurdert" {
		t.Errorf("PositionLabel(nil) = %q, want %q", got, "Ikke vurdert")
	}
	two := 2
	if got := PositionLabel(&two); got == "" {
		t.Error("PositionLabel(&2) returned empty string")
	}
}

func TestPositionWordIsTheDominantSignal(t *testing.T) {
	one, two, minusOne := 1, 2, -1
	cases := []struct {
		p    *int
		want string
	}{
		{nil, "Ikke vurdert"},
		{&one, "FOR"},
		{&two, "STERKT FOR"},
		{&minusOne, "MOT"},
	}
	for _, tt := range cases {
		if got := PositionWord(tt.p); got != tt.want {
			t.Errorf("PositionWord(%v) = %q, want %q", tt.p, got, tt.want)
		}
	}
}

func TestCellHasEvidenceGatesTheCollapsedEmptyState(t *testing.T) {
	empty := Cell{EvidensstyrkeCount: 0}
	if empty.HasEvidence() {
		t.Error("HasEvidence() = true for a cell with zero evidence items")
	}
	nonEmpty := Cell{EvidensstyrkeCount: 1}
	if !nonEmpty.HasEvidence() {
		t.Error("HasEvidence() = false for a cell with one evidence item")
	}
}

func TestEvidensstyrkeCapClampsAUniformlyCappedCell(t *testing.T) {
	// A cell whose only evidence item was hand-reviewed and found to
	// rest solely on a merknad with no resolving vote (see
	// data.Evidence.EvidensstyrkeCap doc, and the 5 utsagn-06 files it
	// was added for 2026-09-26) must not show "Sterk" just because the
	// source_tier is A.
	items := []data.Evidence{
		{SourceTier: "A", EvidensstyrkeCap: "moderat"},
	}
	if got := evidensstyrkeLabel(len(items), items); got != "Moderat" {
		t.Errorf("evidensstyrkeLabel with uniform moderat cap = %q, want %q", got, "Moderat")
	}
}

func TestEvidensstyrkeCapNeverRaisesTheLabel(t *testing.T) {
	// A cap only lowers; a "svak" cap on a bestTier-B cell must stay
	// "Svak", not jump up to "Moderat".
	items := []data.Evidence{
		{SourceTier: "B", EvidensstyrkeCap: "svak"},
	}
	if got := evidensstyrkeLabel(len(items), items); got != "Svak" {
		t.Errorf("evidensstyrkeLabel with svak cap on bestTier B = %q, want %q", got, "Svak")
	}
}

func TestEvidensstyrkeCapOnlyAppliesWhenEveryItemAgrees(t *testing.T) {
	// A single corroborating item without a cap (e.g. an actual
	// recorded vote for the same cell) must pull the label back up —
	// the cap exists for cells whose ENTIRE evidence was found wanting,
	// not for a hand-review note on just one of several items.
	items := []data.Evidence{
		{SourceTier: "A", EvidensstyrkeCap: "moderat"},
		{SourceTier: "A"},
	}
	if got := evidensstyrkeLabel(len(items), items); got != "Sterk" {
		t.Errorf("evidensstyrkeLabel with a mixed cap = %q, want %q (cap should not apply)", got, "Sterk")
	}
}

func TestEvidensstyrkeNoCapUnaffected(t *testing.T) {
	items := []data.Evidence{{SourceTier: "A"}}
	if got := evidensstyrkeLabel(len(items), items); got != "Sterk" {
		t.Errorf("evidensstyrkeLabel with no cap = %q, want %q", got, "Sterk")
	}
}

func TestHoyreKjernekraftEierskapCellIsClampedByRealData(t *testing.T) {
	// End-to-end regression against the real dataset, not synthetic
	// items: utsagn-06/h's only evidence is the hand-reviewed
	// merknad-only item capped 2026-09-26 (see
	// 27-hoyre-privat-finansiering.yaml) — ComputeCell must actually
	// apply the cap through the real load path, not just in the
	// unit-level tests above.
	cell := ComputeCell(data.Store, "utsagn-06", "h")
	if cell.Evidensstyrke != "Moderat" {
		t.Errorf("utsagn-06/h Evidensstyrke = %q, want %q", cell.Evidensstyrke, "Moderat")
	}
}

func TestStrengthBasisIgnoresUncodedItemsWhenAnyIsCoded(t *testing.T) {
	// A programme (tier C) is the only coded evidence; an uncoded tier-A
	// context item sits next to it. The label must describe the
	// programme, so the basis is the coded item alone.
	one := 1
	items := []data.Evidence{
		{SourceTier: "C", Position: &one},
		{SourceTier: "A"},
	}
	basis := strengthBasis(items)
	if len(basis) != 1 || basis[0].SourceTier != "C" {
		t.Fatalf("strengthBasis = %+v, want only the coded tier-C item", basis)
	}
	if got := evidensstyrkeLabel(len(items), basis); got != "Svak" {
		t.Errorf("label = %q, want %q", got, "Svak")
	}
}

func TestStrengthBasisIsEmptyWhenNoneIsCoded(t *testing.T) {
	items := []data.Evidence{{SourceTier: "A"}, {SourceTier: "C"}}
	basis := strengthBasis(items)
	if len(basis) != 0 {
		t.Errorf("strengthBasis kept %d items, want 0 (no coded item, so no position to rate)", len(basis))
	}
	if got := evidensstyrkeLabel(len(items), basis); got != noCodedPosition {
		t.Errorf("label = %q, want %q", got, noCodedPosition)
	}
}

func TestUncodedCellIsNeverRatedOnTheStrengthScale(t *testing.T) {
	// Invariant over the whole dataset: a cell with no coded position
	// has no position whose documentation could be Svak, Moderat or
	// Sterk. It used to fall back to rating its uncoded context, so Ap
	// on utsagn-57 showed "Ikke vurdert" next to "Sterk".
	uncodedWithSources := 0
	for _, st := range data.Store.Statements {
		for _, p := range data.Store.Parties {
			cell := ComputeCell(data.Store, st.ID, p.ID)
			if cell.PartyPosition != nil {
				continue
			}
			want := "Ingen evidens innhentet ennå"
			if cell.EvidensstyrkeCount > 0 {
				want = noCodedPosition
				uncodedWithSources++
			}
			if cell.Evidensstyrke != want {
				t.Errorf("%s/%s: uncoded cell with %d source(s) has Evidensstyrke %q, want %q",
					st.ID, p.ID, cell.EvidensstyrkeCount, cell.Evidensstyrke, want)
			}
			if cell.EvidensstyrkeBasis != 0 {
				t.Errorf("%s/%s: uncoded cell has EvidensstyrkeBasis %d, want 0", st.ID, p.ID, cell.EvidensstyrkeBasis)
			}
		}
	}
	// The loop must have met the cells this test exists for, or it
	// passes vacuously. Was 3 until 2026-10-13, then 2, as Rødt's and
	// Sp's programmer were coded on utsagn-45 and those cells stopped
	// being uncoded-with-sources cells.
	if uncodedWithSources < 1 {
		t.Errorf("found %d uncoded cells with sources, want at least 1 (utsagn-06/sv)", uncodedWithSources)
	}
}

func TestKnownUncodedCellsSayNoCodedPosition(t *testing.T) {
	for _, c := range []struct{ statement, party string }{
		{"utsagn-06", "sv"},
	} {
		cell := ComputeCell(data.Store, c.statement, c.party)
		if cell.PartyPosition != nil {
			t.Errorf("%s/%s is coded; this test assumes it is not", c.statement, c.party)
		}
		if cell.EvidensstyrkeCount == 0 {
			t.Errorf("%s/%s has no sources; this test assumes it has", c.statement, c.party)
		}
		if cell.Evidensstyrke != noCodedPosition {
			t.Errorf("%s/%s Evidensstyrke = %q, want %q", c.statement, c.party, cell.Evidensstyrke, noCodedPosition)
		}
	}
}

func TestProgrammeOnlyCellsOnUtsagn45AreNotSterk(t *testing.T) {
	// End-to-end against the real dataset: each of these cells is coded
	// only from a party programme (tier C). Innst. 464 S sits next to
	// each as uncoded tier-A context and used to lift all six to
	// "Sterk" (2026-10-02 trust audit).
	for _, p := range []string{"ap", "frp", "h", "krf", "mdg", "sv"} {
		cell := ComputeCell(data.Store, "utsagn-45", p)
		if cell.PartyPosition == nil {
			t.Errorf("utsagn-45/%s has no coded position; this test assumes one", p)
		}
		if cell.Evidensstyrke != "Svak" {
			t.Errorf("utsagn-45/%s Evidensstyrke = %q, want %q", p, cell.Evidensstyrke, "Svak")
		}
	}
}

func TestUncodedVoteKeepsTheMerknadCapOnUtsagn06(t *testing.T) {
	// Ap, Sp and MDG are coded +1 from a capped merknad (files 29-31),
	// and their uncoded, uncapped vote against Rødt's forslag 30-32
	// (files 701-703) is listed next to it. The vote must be counted,
	// but must not break the cap and lift the cell to "Sterk".
	for _, p := range []string{"ap", "sp", "mdg"} {
		cell := ComputeCell(data.Store, "utsagn-06", p)
		if cell.EvidensstyrkeCount != 2 {
			t.Errorf("utsagn-06/%s EvidensstyrkeCount = %d, want 2 (merknad + vote)", p, cell.EvidensstyrkeCount)
		}
		if cell.EvidensstyrkeBasis != 1 {
			t.Errorf("utsagn-06/%s EvidensstyrkeBasis = %d, want 1 (only the merknad is coded)", p, cell.EvidensstyrkeBasis)
		}
		if cell.PartyPosition == nil || *cell.PartyPosition != 1 {
			t.Errorf("utsagn-06/%s PartyPosition changed, want +1", p)
		}
		if cell.Evidensstyrke != "Moderat" {
			t.Errorf("utsagn-06/%s Evidensstyrke = %q, want %q", p, cell.Evidensstyrke, "Moderat")
		}
	}
}

// A cell that holds positions on both sides of zero must not be presented as its
// mean. +2 and -2 average to 0, and 0 on this scale reads as "nøytral/delt",
// which is false about both observations. This is the defect a harvester found in
// the utsagn-12 FrP cell: a documented change of position displayed as neutrality.
func TestPositionTextShowsTheSpreadInsteadOfAMeanThatLies(t *testing.T) {
	zero := 0
	split := Cell{PartyPosition: &zero, PositionMin: -2, PositionMax: 2, PositionYears: []int{2022, 2025}}
	got := split.PositionText()
	if !strings.Contains(got, "til") {
		t.Errorf("PositionText() = %q, want the two ends of the spread", got)
	}
	for _, want := range []string{"-2", "+2", "2022", "2025"} {
		if !strings.Contains(got, strings.Replace(want, "-", "−", 1)) {
			t.Errorf("PositionText() = %q, missing %q", got, want)
		}
	}
	if !split.PositionDisagrees() {
		t.Error("PositionDisagrees() = false for a cell holding -2 and +2")
	}

	// A cell whose positions agree keeps the plain label: a mean is a fair summary
	// there, and replacing it with a range would overstate a single stance.
	two := 2
	agree := Cell{PartyPosition: &two, PositionMin: 2, PositionMax: 2, PositionYears: []int{2025}}
	if agree.PositionDisagrees() {
		t.Error("PositionDisagrees() = true for a cell holding only +2")
	}
	if got := agree.PositionText(); strings.Contains(got, "til") {
		t.Errorf("PositionText() = %q, want a single label for an agreeing cell", got)
	}

	// No position at all must never read as neutral.
	if got := (Cell{}).PositionText(); got != "Ikke vurdert" {
		t.Errorf("PositionText() on an empty cell = %q, want %q", got, "Ikke vurdert")
	}
}

// The consistency label used to read only consistency_flag and never a date, so a
// cell with two dated observations was labelled "ikke nok data" even when it
// documented a reversal. Each branch is asserted separately.
func TestKonsistensLabelReadsTheDates(t *testing.T) {
	items := []data.Evidence{{Position: ptr(1), Date: "2025-06-05"}}

	if got := konsistensLabel(items, []int{2022, 2025}, true); !strings.Contains(got, "Endret posisjon") ||
		!strings.Contains(got, "2022") || !strings.Contains(got, "2025") {
		t.Errorf("konsistensLabel(two years, disagreeing) = %q, want a change naming both years", got)
	}
	if got := konsistensLabel(items, []int{2022, 2025}, false); !strings.Contains(got, "Samme posisjon") {
		t.Errorf("konsistensLabel(two years, agreeing) = %q, want the same-position label", got)
	}
	if got := konsistensLabel(items, []int{2025}, false); !strings.Contains(got, "Ikke nok data") {
		t.Errorf("konsistensLabel(one year) = %q, want the honest not-enough-data label", got)
	}
	if got := konsistensLabel(nil, nil, false); got != "Ingen evidens innhentet ennå" {
		t.Errorf("konsistensLabel(no items) = %q", got)
	}

	// An author-set flag outranks the dates: it is a judgement, not arithmetic.
	flagged := []data.Evidence{{Position: ptr(1), Date: "2025-06-05", ConsistencyFlag: "consistent"}}
	if got := konsistensLabel(flagged, []int{2022, 2025}, true); strings.Contains(got, "Endret") {
		t.Errorf("konsistensLabel(flagg satt) = %q, want the author's flag to win", got)
	}
}

func ptr(n int) *int { return &n }

// The cell's integer is the newest row, not the mean of the rows. Averaging let a
// weaker document drag a stronger one (a +1 vote pulled a +2 own instrument down to
// "1 (for)") and made a documented reversal print "0 (nøytral/delt)", true of neither
// date. The expectation is derived from the evidence here rather than hardcoded, so a
// cell gaining or losing rows does not silently retire the test — and a vacuous pass
// is impossible, because the test fails if no cell exercises the difference.
func TestCellPositionIsTheNewestRowNotTheMean(t *testing.T) {
	// Group the real coded rows the same way ComputeCell will see them.
	type row struct {
		date, id string
		pos      int
	}
	cells := map[[2]string][]row{}
	for _, e := range data.Store.Evidence {
		if e.Position == nil {
			continue
		}
		k := [2]string{e.StatementID, e.PartyID}
		cells[k] = append(cells[k], row{e.Date, e.ID, *e.Position})
	}

	checked, differing := 0, 0
	for k, rows := range cells {
		if len(rows) < 2 {
			continue
		}
		// Newest by (date, id), which is what ComputeCell does.
		newest := rows[0]
		sum := 0
		lo, hi := rows[0].pos, rows[0].pos
		for _, r := range rows {
			sum += r.pos
			if r.pos < lo {
				lo = r.pos
			}
			if r.pos > hi {
				hi = r.pos
			}
			if r.date > newest.date || (r.date == newest.date && r.id > newest.id) {
				newest = r
			}
		}
		mean := sum / len(rows)
		cell := ComputeCell(data.Store, k[0], k[1])
		if cell.PartyPosition == nil {
			t.Fatalf("%s/%s: PartyPosition is nil though %d rows are coded", k[0], k[1], len(rows))
		}
		if *cell.PartyPosition != newest.pos {
			t.Errorf("%s/%s: PartyPosition = %d, want %d (the newest row, not the mean %d)",
				k[0], k[1], *cell.PartyPosition, newest.pos, mean)
		}
		checked++
		if newest.pos != mean {
			differing++
		}
		// A range must be shown whenever the rows differ at all, same side included.
		if lo != hi && !strings.Contains(cell.PositionText(), "til") {
			t.Errorf("%s/%s: PositionText() = %q, want a range for rows %d..%d",
				k[0], k[1], cell.PositionText(), lo, hi)
		}
		// Only a sign flip is a change of position; a change of strength is not.
		if (lo < 0 && hi > 0) != cell.PositionDisagrees() {
			t.Errorf("%s/%s: PositionDisagrees() = %v for rows %d..%d",
				k[0], k[1], cell.PositionDisagrees(), lo, hi)
		}
	}
	if checked == 0 {
		t.Fatal("no cell holds two coded rows: the assertion would pass on nothing")
	}
	if differing == 0 {
		t.Fatal("no cell's newest row differs from its mean: the test cannot tell the two rules apart")
	}
	t.Logf("%d multi-row cells checked, %d where newest and mean disagree", checked, differing)
}

func TestWholeDatasetNeverSaysSammePosisjonWhenMinMaxDiffer(t *testing.T) {
	ds := data.Store
	checked := 0
	for _, st := range ds.Statements {
		for _, p := range ds.Parties {
			cell := ComputeCell(ds, st.ID, p.ID)
			if cell.PartyPosition == nil {
				continue
			}
			checked++
			if cell.PositionMin != cell.PositionMax && strings.HasPrefix(cell.Konsistens, "Samme posisjon") {
				t.Errorf("%s/%s: PositionMin=%d, PositionMax=%d, yet Konsistens=%q",
					st.ID, p.ID, cell.PositionMin, cell.PositionMax, cell.Konsistens)
			}
		}
	}
	if checked == 0 {
		t.Fatal("checked zero coded cells")
	}
}

func TestKonsistensSummaryAndKindCoversShiftsAndAuthorFlags(t *testing.T) {
	// (0, -1) across 2 years via ComputeCell -> Endret posisjon, ConsistencyChangedOrSplit (never Samme posisjon).
	dsZeroShift := &data.Dataset{
		Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
		Evidence: []data.Evidence{
			{ID: "e1", StatementID: "s1", PartyID: "v", Date: "2025-05-20", Position: ptr(-1)},
			{ID: "e2", StatementID: "s1", PartyID: "v", Date: "2026-03-01", Position: ptr(0)},
		},
	}
	cZero := ComputeCell(dsZeroShift, "s1", "v")
	if cZero.ConsistencyKind != ConsistencyChangedOrSplit || !strings.HasPrefix(cZero.Konsistens, "Endret posisjon mellom 2025 og 2026") {
		t.Errorf("(0, -1) cell: Konsistens=%q ConsistencyKind=%q, want Endret posisjon mellom 2025 og 2026 / %q",
			cZero.Konsistens, cZero.ConsistencyKind, ConsistencyChangedOrSplit)
	}

	// (+1, +2) across 2 years -> Samme retning, ulik styrke, ConsistencySameDirectionShift.
	dsSameDir := &data.Dataset{
		Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
		Evidence: []data.Evidence{
			{ID: "e1", StatementID: "s1", PartyID: "sv", Date: "2022-05-01", Position: ptr(1)},
			{ID: "e2", StatementID: "s1", PartyID: "sv", Date: "2025-06-01", Position: ptr(2)},
		},
	}
	cSameDir := ComputeCell(dsSameDir, "s1", "sv")
	if cSameDir.ConsistencyKind != ConsistencySameDirectionShift || !strings.HasPrefix(cSameDir.Konsistens, "Samme retning, ulik styrke i 2022 og 2025") {
		t.Errorf("(+1, +2) cell: Konsistens=%q ConsistencyKind=%q, want Samme retning, ulik styrke i 2022 og 2025 / %q",
			cSameDir.Konsistens, cSameDir.ConsistencyKind, ConsistencySameDirectionShift)
	}

	// (+2, +2) across 2 years -> Samme posisjon, ConsistencyConsistent.
	dsSame := &data.Dataset{
		Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
		Evidence: []data.Evidence{
			{ID: "e1", StatementID: "s1", PartyID: "h", Date: "2022-05-01", Position: ptr(2)},
			{ID: "e2", StatementID: "s1", PartyID: "h", Date: "2025-06-01", Position: ptr(2)},
		},
	}
	cSame := ComputeCell(dsSame, "s1", "h")
	if cSame.ConsistencyKind != ConsistencyConsistent || !strings.HasPrefix(cSame.Konsistens, "Samme posisjon i 2022 og 2025") {
		t.Errorf("(+2, +2) cell: Konsistens=%q ConsistencyKind=%q, want Samme posisjon i 2022 og 2025 / %q",
			cSame.Konsistens, cSame.ConsistencyKind, ConsistencyConsistent)
	}

	// Author flags map to their expected ConsistencyKind.
	flagCases := []struct {
		flag string
		want ConsistencyKind
	}{
		{"consistent", ConsistencyConsistent},
		{"contradiction", ConsistencyChangedOrSplit},
		{"tension", ConsistencyChangedOrSplit},
		{"changed_position", ConsistencyChangedOrSplit},
		{"coalition_constraint", ConsistencyInsufficient},
		{"not_comparable", ConsistencyInsufficient},
		{"insufficient_evidence", ConsistencyInsufficient},
	}
	for _, tc := range flagCases {
		items := []data.Evidence{{ID: "e1", Date: "2025-01-01", Position: ptr(1), ConsistencyFlag: tc.flag}}
		_, gotKind := konsistensSummary(items, []int{2025}, true, 1, 1)
		if gotKind != tc.want {
			t.Errorf("flag %q -> ConsistencyKind %q, want %q", tc.flag, gotKind, tc.want)
		}
	}
}

func TestKonsistensSummaryMultiFlagSeverityResolution(t *testing.T) {
	// Multi-flag cell across 2 years with identical numeric positions (+1, +1)
	// carrying {"consistent", "contradiction"} must NOT drop flags and fall back
	// to "Samme posisjon"; "contradiction" must win deterministically.
	for _, order := range [][]string{
		{"consistent", "contradiction"},
		{"contradiction", "consistent"},
	} {
		ds := &data.Dataset{
			Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
			Evidence: []data.Evidence{
				{ID: "e1", StatementID: "s1", PartyID: "ap", Date: "2024-05-01", Position: ptr(1), ConsistencyFlag: order[0]},
				{ID: "e2", StatementID: "s1", PartyID: "ap", Date: "2025-05-01", Position: ptr(1), ConsistencyFlag: order[1]},
			},
		}
		cell := ComputeCell(ds, "s1", "ap")
		wantLabel := humanConsistencyFlag("contradiction")
		if cell.Konsistens != wantLabel || cell.ConsistencyKind != ConsistencyChangedOrSplit {
			t.Errorf("order %v (+1,+1 across 2024..2025): Konsistens=%q ConsistencyKind=%q, want %q / %q",
				order, cell.Konsistens, cell.ConsistencyKind, wantLabel, ConsistencyChangedOrSplit)
		}
	}

	// {"consistent", "tension"} on single year must resolve to "tension"
	// (ConsistencyChangedOrSplit), not "Ikke nok data".
	dsSingleYear := &data.Dataset{
		Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
		Evidence: []data.Evidence{
			{ID: "e1", StatementID: "s1", PartyID: "h", Date: "2025-02-01", Position: ptr(1), ConsistencyFlag: "consistent"},
			{ID: "e2", StatementID: "s1", PartyID: "h", Date: "2025-06-01", Position: ptr(1), ConsistencyFlag: "tension"},
		},
	}
	cSingle := ComputeCell(dsSingleYear, "s1", "h")
	if cSingle.Konsistens != humanConsistencyFlag("tension") || cSingle.ConsistencyKind != ConsistencyChangedOrSplit {
		t.Errorf("{\"consistent\",\"tension\"} single year: Konsistens=%q ConsistencyKind=%q, want %q / %q",
			cSingle.Konsistens, cSingle.ConsistencyKind, humanConsistencyFlag("tension"), ConsistencyChangedOrSplit)
	}

	// Pairwise severity priority checks, repeated to catch map iteration non-determinism.
	cases := []struct {
		name     string
		flags    []string
		wantFlag string
		wantKind ConsistencyKind
	}{
		{
			name:     "tension_vs_changed_position",
			flags:    []string{"tension", "changed_position"},
			wantFlag: "changed_position",
			wantKind: ConsistencyChangedOrSplit,
		},
		{
			name:     "changed_position_vs_contradiction",
			flags:    []string{"changed_position", "contradiction"},
			wantFlag: "contradiction",
			wantKind: ConsistencyChangedOrSplit,
		},
		{
			name:     "coalition_constraint_vs_tension",
			flags:    []string{"coalition_constraint", "tension"},
			wantFlag: "tension",
			wantKind: ConsistencyChangedOrSplit,
		},
		{
			name:     "not_comparable_vs_coalition_constraint",
			flags:    []string{"not_comparable", "coalition_constraint"},
			wantFlag: "coalition_constraint",
			wantKind: ConsistencyInsufficient,
		},
		{
			name:     "insufficient_evidence_vs_not_comparable",
			flags:    []string{"insufficient_evidence", "not_comparable"},
			wantFlag: "not_comparable",
			wantKind: ConsistencyInsufficient,
		},
		{
			name:     "consistent_vs_insufficient_evidence",
			flags:    []string{"consistent", "insufficient_evidence"},
			wantFlag: "insufficient_evidence",
			wantKind: ConsistencyInsufficient,
		},
		{
			name:     "unknown_after_recognized_non_consistent",
			flags:    []string{"custom_flag", "not_comparable"},
			wantFlag: "not_comparable",
			wantKind: ConsistencyInsufficient,
		},
		{
			name:     "unknown_beats_consistent",
			flags:    []string{"consistent", "custom_flag"},
			wantFlag: "custom_flag",
			wantKind: ConsistencyInsufficient,
		},
		{
			name:     "multiple_unknown_sorted_deterministically",
			flags:    []string{"z_custom", "a_custom", "consistent"},
			wantFlag: "a_custom",
			wantKind: ConsistencyInsufficient,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]data.Evidence, 0, len(tc.flags))
			for i, f := range tc.flags {
				items = append(items, data.Evidence{
					ID:              "e" + string(rune('1'+i)),
					Date:            "2025-01-01",
					Position:        ptr(1),
					ConsistencyFlag: f,
				})
			}
			wantLabel := humanConsistencyFlag(tc.wantFlag)
			for i := 0; i < 20; i++ {
				gotLabel, gotKind := konsistensSummary(items, []int{2024, 2025}, true, 1, 1)
				if gotLabel != wantLabel || gotKind != tc.wantKind {
					t.Fatalf("iter %d: flags=%v -> (%q, %q), want (%q, %q)",
						i, tc.flags, gotLabel, gotKind, wantLabel, tc.wantKind)
				}
			}
		})
	}
}

func TestEvidensstyrkeRankIgnoresEmptyAndUnknownTiers(t *testing.T) {
	// Empty or unknown source_tier must NEVER sort below "A" in ASCII order
	// ("" < "A" used to make an untiered item beat a tier-A primary source).
	cases := []struct {
		name  string
		tiers []string
		want  string
	}{
		{name: "empty_before_A", tiers: []string{"", "A"}, want: "Sterk"},
		{name: "A_before_empty", tiers: []string{"A", ""}, want: "Sterk"},
		{name: "empty_before_B", tiers: []string{"", "B"}, want: "Moderat"},
		{name: "unknown_before_B", tiers: []string{"0", "B"}, want: "Moderat"},
		{name: "lowercase_before_C", tiers: []string{"z", "C"}, want: "Svak"},
		{name: "only_empty", tiers: []string{""}, want: "Svak"},
		{name: "E_and_A", tiers: []string{"E", "A"}, want: "Sterk"},
		{name: "D_and_B", tiers: []string{"D", "B"}, want: "Moderat"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]data.Evidence, 0, len(tc.tiers))
			for _, tier := range tc.tiers {
				items = append(items, data.Evidence{SourceTier: tier, Position: ptr(1)})
			}
			if got := evidensstyrkeLabel(len(items), items); got != tc.want {
				t.Errorf("evidensstyrkeLabel(%v) = %q, want %q", tc.tiers, got, tc.want)
			}
		})
	}
}

func TestComputeCellDateComparisonHandlesUndatedAndWhitespace(t *testing.T) {
	cases := []struct {
		name    string
		items   []data.Evidence
		wantPos int
	}{
		{
			name: "iso_date_beats_freeform_undated",
			items: []data.Evidence{
				{ID: "e1", StatementID: "s1", PartyID: "ap", Date: "ukjent", Position: ptr(-2)},
				{ID: "e2", StatementID: "s1", PartyID: "ap", Date: "2025-06-01", Position: ptr(2)},
			},
			wantPos: 2,
		},
		{
			name: "trimmed_newer_iso_beats_older_iso",
			items: []data.Evidence{
				{ID: "e1", StatementID: "s1", PartyID: "ap", Date: "2024-12-31", Position: ptr(-1)},
				{ID: "e2", StatementID: "s1", PartyID: "ap", Date: " 2025-06-01 ", Position: ptr(2)},
			},
			wantPos: 2,
		},
		{
			name: "iso_date_beats_empty_date",
			items: []data.Evidence{
				{ID: "e1", StatementID: "s1", PartyID: "ap", Date: "", Position: ptr(-2)},
				{ID: "e2", StatementID: "s1", PartyID: "ap", Date: "2022-01-01", Position: ptr(1)},
			},
			wantPos: 1,
		},
		{
			name: "full_date_beats_year_only_in_same_year",
			items: []data.Evidence{
				{ID: "e1", StatementID: "s1", PartyID: "ap", Date: "2025 (landsmøtevedtatt partiprogram)", Position: ptr(-1)},
				{ID: "e2", StatementID: "s1", PartyID: "ap", Date: "2025-11-30", Position: ptr(2)},
			},
			wantPos: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := &data.Dataset{
				Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
				Evidence:   tc.items,
			}
			cell := ComputeCell(ds, "s1", "ap")
			if cell.PartyPosition == nil || *cell.PartyPosition != tc.wantPos {
				t.Errorf("PartyPosition = %v, want %d", cell.PartyPosition, tc.wantPos)
			}
		})
	}
}

func TestKonsistensSummaryDetectsIntraYearReversalAndZeroStraddle(t *testing.T) {
	// Unflagged intra-year sign reversal (-1 and +1 both in 2026) must report
	// "Endret posisjon i 2026" and ConsistencyChangedOrSplit, never fall back
	// to "Ikke nok data til å vurdere utvikling over tid".
	dsReversal := &data.Dataset{
		Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
		Evidence: []data.Evidence{
			{ID: "e1", StatementID: "s1", PartyID: "sp", Date: "2026-04-28", Position: ptr(1)},
			{ID: "e2", StatementID: "s1", PartyID: "sp", Date: "2026-12-11", Position: ptr(-1)},
		},
	}
	cRev := ComputeCell(dsReversal, "s1", "sp")
	if cRev.ConsistencyKind != ConsistencyChangedOrSplit || cRev.Konsistens != "Endret posisjon i 2026" {
		t.Errorf("intra-year (+1, -1): Konsistens=%q ConsistencyKind=%q, want %q / %q",
			cRev.Konsistens, cRev.ConsistencyKind, "Endret posisjon i 2026", ConsistencyChangedOrSplit)
	}

	// Unflagged intra-year zero-straddling shifts (0, +1) and (0, -1) also
	// report "Endret posisjon i YYYY" / ConsistencyChangedOrSplit.
	for _, pair := range [][2]int{{0, 1}, {0, -1}} {
		dsZero := &data.Dataset{
			Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
			Evidence: []data.Evidence{
				{ID: "e1", StatementID: "s1", PartyID: "ap", Date: "2026-03-01", Position: ptr(pair[0])},
				{ID: "e2", StatementID: "s1", PartyID: "ap", Date: "2026-11-01", Position: ptr(pair[1])},
			},
		}
		cZero := ComputeCell(dsZero, "s1", "ap")
		if cZero.ConsistencyKind != ConsistencyChangedOrSplit || cZero.Konsistens != "Endret posisjon i 2026" {
			t.Errorf("intra-year %v: Konsistens=%q ConsistencyKind=%q, want %q / %q",
				pair, cZero.Konsistens, cZero.ConsistencyKind, "Endret posisjon i 2026", ConsistencyChangedOrSplit)
		}
	}

	// Same-side strength differences within one year (+1, +2 in 2026) keep
	// the conservative insufficient-data label.
	dsSameDir := &data.Dataset{
		Statements: []data.Statement{{ID: "s1", Dimension: "D"}},
		Evidence: []data.Evidence{
			{ID: "e1", StatementID: "s1", PartyID: "h", Date: "2026-04-28", Position: ptr(1)},
			{ID: "e2", StatementID: "s1", PartyID: "h", Date: "2026-12-11", Position: ptr(2)},
		},
	}
	cSame := ComputeCell(dsSameDir, "s1", "h")
	if cSame.ConsistencyKind != ConsistencyInsufficient || cSame.Konsistens != "Ikke nok data til å vurdere utvikling over tid" {
		t.Errorf("intra-year same-side (+1, +2): Konsistens=%q ConsistencyKind=%q, want insufficient",
			cSame.Konsistens, cSame.ConsistencyKind)
	}
}

func TestWholeDatasetZeroStraddlingCellsAreMarkedChangedOrSplit(t *testing.T) {
	// Any coded cell whose min and max positions cross or touch zero must never
	// claim "Ikke nok data til å vurdere utvikling over tid".
	for _, st := range data.Store.Statements {
		for _, p := range data.Store.Parties {
			cell := ComputeCell(data.Store, st.ID, p.ID)
			if cell.PartyPosition == nil || cell.PositionMin == cell.PositionMax {
				continue
			}
			sameSide := (cell.PositionMin > 0 && cell.PositionMax > 0) || (cell.PositionMin < 0 && cell.PositionMax < 0)
			if sameSide {
				continue
			}
			if cell.ConsistencyKind != ConsistencyChangedOrSplit {
				t.Errorf("%s/%s: min=%d max=%d Konsistens=%q ConsistencyKind=%q, want %q",
					st.ID, p.ID, cell.PositionMin, cell.PositionMax, cell.Konsistens, cell.ConsistencyKind, ConsistencyChangedOrSplit)
			}
			if cell.Konsistens == "Ikke nok data til å vurdere utvikling over tid" {
				t.Errorf("%s/%s: disagreeing cell (min=%d max=%d) fell through to %q",
					st.ID, p.ID, cell.PositionMin, cell.PositionMax, cell.Konsistens)
			}
		}
	}

	// Specifically verify utsagn-19/sp (intra-year shift 2026-04 -> 2026-12).
	sp19 := ComputeCell(data.Store, "utsagn-19", "sp")
	if !sp19.PositionDisagrees() || sp19.ConsistencyKind != ConsistencyChangedOrSplit || sp19.Konsistens != "Endret standpunkt (eksplisitt)" {
		t.Errorf("utsagn-19/sp: PositionDisagrees=%v ConsistencyKind=%q Konsistens=%q, want true / %q / %q",
			sp19.PositionDisagrees(), sp19.ConsistencyKind, sp19.Konsistens, ConsistencyChangedOrSplit, "Endret standpunkt (eksplisitt)")
	}
}

func TestUtsagn23CellPositionsPreserveApril2026CodingsAndUtsagn61Caps(t *testing.T) {
	want23 := map[string]int{
		"sv": 2, "rodt": 2, "mdg": 2, "v": 1,
		"ap": -1, "frp": -1, "h": -1, "sp": -1, "krf": -1,
	}
	for pid, want := range want23 {
		cell := ComputeCell(data.Store, "utsagn-23", pid)
		if cell.PartyPosition == nil || *cell.PartyPosition != want {
			t.Errorf("utsagn-23/%s PartyPosition = %v, want %d", pid, cell.PartyPosition, want)
		}
	}

	for _, pid := range []string{"sv", "rodt", "ap"} {
		cell := ComputeCell(data.Store, "utsagn-61", pid)
		if cell.Evidensstyrke != "Moderat" {
			t.Errorf("utsagn-61/%s Evidensstyrke = %q, want %q (innstilling/innstilt row capped to moderat)", pid, cell.Evidensstyrke, "Moderat")
		}
	}
}
