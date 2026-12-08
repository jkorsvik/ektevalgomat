package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func TestFormatMrdRoundedEdgeCases(t *testing.T) {
	cases := []struct {
		kr   int64
		want string
	}{
		{0, "0,0"},
		{49_999_999, "0,0"},
		{-49_999_999, "0,0"},
		{50_000_000, "+0,1"},
		{-50_000_000, "−0,1"},
		{150_000_000, "+0,2"},
		{-150_000_000, "−0,2"},
		{12_035_349_000, "+12,0"},
		{-163_199_027_000, "−163,2"},
		{-2_433_257_000, "−2,4"},
	}
	for _, tc := range cases {
		got := formatMrdRounded(tc.kr)
		if got != tc.want {
			t.Errorf("formatMrdRounded(%d) = %q, want %q", tc.kr, got, tc.want)
		}
		if got == "−0,0" || got == "-0,0" || got == "+0,0" {
			t.Errorf("formatMrdRounded(%d) emitted signed zero %q", tc.kr, got)
		}
	}
}

func TestBudgetStageLabelIncludesRammevedtak(t *testing.T) {
	if got, want := budgetStageLabel("rammevedtak"), "Rammevedtak (Stortinget)"; got != want {
		t.Errorf("budgetStageLabel(\"rammevedtak\") = %q, want %q", got, want)
	}
}

func TestBuildRammer2027SectionAndSorting(t *testing.T) {
	s := buildRammer2027Section(data.Store)
	if len(s.Rows) != 22 {
		t.Fatalf("len(Rows) = %d, want 22", len(s.Rows))
	}
	if s.VoteFor != 52 || s.VoteMot != 49 {
		t.Errorf("vote = %d-%d, want 52-49", s.VoteFor, s.VoteMot)
	}
	if len(s.Totals.Cells) != len(s.Cols) {
		t.Fatalf("Totals.Cells len = %d, want %d", len(s.Totals.Cells), len(s.Cols))
	}
	// Default ordering is 1..22
	for i, r := range s.Rows {
		if r.Area != i+1 {
			t.Errorf("default row %d has Area = %d, want %d", i, r.Area, i+1)
		}
	}

	bySpread := sortRammer2027Rows(s, "spredning")
	if bySpread.Sort != "spredning" {
		t.Errorf("Sort = %q, want spredning", bySpread.Sort)
	}
	for i := 1; i < len(bySpread.Rows); i++ {
		if bySpread.Rows[i].SpreadKr > bySpread.Rows[i-1].SpreadKr {
			t.Errorf("spredning sort violated at index %d: %d > %d", i, bySpread.Rows[i].SpreadKr, bySpread.Rows[i-1].SpreadKr)
		}
	}
	// Area 21 (Skatter og avgifter) has huge spread (~265 mrd) so it must be first.
	if bySpread.Rows[0].Area != 21 {
		t.Errorf("spredning top area = %d, want 21", bySpread.Rows[0].Area)
	}

	bySize := sortRammer2027Rows(s, "storrelse")
	if bySize.Sort != "storrelse" {
		t.Errorf("Sort = %q, want storrelse", bySize.Sort)
	}
	for i := 1; i < len(bySize.Rows); i++ {
		if bySize.Rows[i].PeakKr > bySize.Rows[i-1].PeakKr {
			t.Errorf("storrelse sort violated at index %d: %d > %d", i, bySize.Rows[i].PeakKr, bySize.Rows[i-1].PeakKr)
		}
	}

	// Original slice must not have been mutated in place.
	if s.Rows[0].Area != 1 {
		t.Errorf("sortRammer2027Rows mutated input slice: Rows[0].Area = %d, want 1", s.Rows[0].Area)
	}
}

func TestBudsjettRouteRendersRammer2027AndUpdatedStatus(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, path := range []string{"/budsjett", "/budsjett?rammesort=spredning", "/budsjett?rammesort=storrelse"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
		body := rec.Body.String()

		// Outdated pre-vote copy must be gone.
		if strings.Contains(body, "Ingenting er vedtatt ennå") {
			t.Errorf("GET %s still contains outdated copy \"Ingenting er vedtatt ennå\"", path)
		}
		// Zero inline styles (CSP style-src 'self').
		if strings.Contains(body, "style=\"") || strings.Contains(body, "style='") {
			t.Errorf("GET %s contains inline style attribute violating CSP", path)
		}

		// Vote tally and key metadata rendered.
		for _, want := range []string{
			"7. desember 2026",
			"52 for",
			"49 mot",
			"200449",
			"28829",
			"Sum (alle 22 områder)",
			"Statsforvaltning mv.",
			"Skatter og avgifter",
			"Utbytte mv.",
			"Klima- og energifondet",
			"Enova",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing expected text %q", path, want)
			}
		}

		// All 22 official area names must appear.
		for area := 1; area <= 22; area++ {
			name := data.RammeAreaName(area)
			if !strings.Contains(body, name) {
				t.Errorf("GET %s missing rammeområde %d (%q)", path, area, name)
			}
		}
	}
}
