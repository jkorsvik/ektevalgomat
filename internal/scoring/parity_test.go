package scoring

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

type goldenFixture struct {
	CellCases []struct {
		Name          string `json:"name"`
		UserAnswer    int    `json:"user_answer"`
		PartyPosition *int   `json:"party_position"`
		ExpectedPct   *int   `json:"expected_pct"`
	} `json:"cell_cases"`
	AggregateCases []struct {
		Name  string `json:"name"`
		Pairs []struct {
			UserAnswer    int  `json:"user_answer"`
			PartyPosition *int `json:"party_position"`
		} `json:"pairs"`
		ExpectedAvg *int `json:"expected_avg"`
		ExpectedN   int  `json:"expected_n"`
	} `json:"aggregate_cases"`
	AcquiescenceCases []struct {
		Name       string   `json:"name"`
		Answer     int      `json:"answer"`
		Parties    []string `json:"parties"`
		Statements []struct {
			ID        string          `json:"id"`
			Positions map[string]*int `json:"positions"`
		} `json:"statements"`
		ExpectedSpread int    `json:"expected_spread"`
		ExpectedBest   string `json:"expected_best"`
		ExpectedWorst  string `json:"expected_worst"`
	} `json:"acquiescence_cases"`
}

// TestGoldenScoringParity verifies Go scoring arithmetic and rounding against
// testdata/golden_scoring.json — the same fixture verified by Node in
// tools/quiz-scoring.test.js — so Go and JS cannot drift on saksmatch or
// rounding rules.
func TestGoldenScoringParity(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "golden_scoring.json"))
	if err != nil {
		t.Fatalf("read golden fixture: %v", err)
	}
	var fx goldenFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("parse golden fixture: %v", err)
	}
	if len(fx.CellCases) == 0 || len(fx.AggregateCases) == 0 || len(fx.AcquiescenceCases) == 0 {
		t.Fatal("golden fixture is missing test sections")
	}

	for _, tc := range fx.CellCases {
		t.Run("cell/"+tc.Name, func(t *testing.T) {
			cell := Cell{PartyPosition: tc.PartyPosition}
			got, ok := cell.SaksmatchPercent(tc.UserAnswer)
			if tc.ExpectedPct == nil {
				if ok {
					t.Errorf("SaksmatchPercent(%d) = (%d, true), want (_, false)", tc.UserAnswer, got)
				}
				return
			}
			if !ok || got != *tc.ExpectedPct {
				t.Errorf("SaksmatchPercent(%d) = (%d, %v), want (%d, true)", tc.UserAnswer, got, ok, *tc.ExpectedPct)
			}
		})
	}

	for _, tc := range fx.AggregateCases {
		t.Run("aggregate/"+tc.Name, func(t *testing.T) {
			sum, n := 0, 0
			for _, p := range tc.Pairs {
				cell := Cell{PartyPosition: p.PartyPosition}
				if pct, ok := cell.SaksmatchPercent(p.UserAnswer); ok {
					sum += pct
					n++
				}
			}
			if n != tc.ExpectedN {
				t.Fatalf("n = %d, want %d", n, tc.ExpectedN)
			}
			if tc.ExpectedAvg == nil {
				if n != 0 {
					t.Errorf("expected unscored (n=0), got n=%d", n)
				}
				return
			}
			got := int(math.Round(float64(sum) / float64(n)))
			if got != *tc.ExpectedAvg {
				t.Errorf("rounded avg = %d, want %d (sum=%d, n=%d)", got, *tc.ExpectedAvg, sum, n)
			}
		})
	}

	for _, tc := range fx.AcquiescenceCases {
		t.Run("acquiescence/"+tc.Name, func(t *testing.T) {
			ds := &data.Dataset{}
			for _, pid := range tc.Parties {
				ds.Parties = append(ds.Parties, data.Party{ID: pid, Short: pid})
			}
			for _, st := range tc.Statements {
				ds.Statements = append(ds.Statements, data.Statement{ID: st.ID, Dimension: "D"})
				for pid, pos := range st.Positions {
					if pos == nil {
						continue
					}
					v := *pos
					ds.Evidence = append(ds.Evidence, data.Evidence{
						ID:          st.ID + "-" + pid,
						StatementID: st.ID,
						PartyID:     pid,
						Date:        "2025-06-01",
						Position:    &v,
						SourceTier:  "A",
					})
				}
			}
			spread, best, worst := AcquiescenceSpread(ds, tc.Answer)
			if spread != tc.ExpectedSpread || best != tc.ExpectedBest || worst != tc.ExpectedWorst {
				t.Errorf("AcquiescenceSpread(answer=%d) = (%d, %q, %q), want (%d, %q, %q)",
					tc.Answer, spread, best, worst, tc.ExpectedSpread, tc.ExpectedBest, tc.ExpectedWorst)
			}
		})
	}
}
