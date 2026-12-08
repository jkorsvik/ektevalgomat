package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func TestPartyProgramConsistencyCountsMatchScoring(t *testing.T) {
	ds := data.Store
	if len(ds.Parties) != 9 {
		t.Fatalf("got %d parties, want 9", len(ds.Parties))
	}
	totalConsistent, totalSplit := 0, 0
	h := newTestServer()
	for _, party := range ds.Parties {
		pp := buildPartyProgramPage(ds, party)
		if got, want := pp.ConsistentCount+pp.SplitCount+pp.SingleSource, len(pp.Statements); got != want {
			t.Errorf("%s: ConsistentCount(%d)+SplitCount(%d)+SingleSource(%d) = %d, want %d",
				party.ID, pp.ConsistentCount, pp.SplitCount, pp.SingleSource, got, want)
		}
		totalConsistent += pp.ConsistentCount
		totalSplit += pp.SplitCount

		body := bodyOf(t, h, "/parti/"+party.ID)
		for _, want := range []string{
			fmt.Sprintf("<strong>%d konsistente</strong>", pp.ConsistentCount),
			fmt.Sprintf("<strong>%d splittede</strong>", pp.SplitCount),
			fmt.Sprintf("<strong>%d med én kilde</strong>", pp.SingleSource),
		} {
			if !strings.Contains(body, want) {
				t.Errorf("/parti/%s missing %q", party.ID, want)
			}
		}
	}
	if totalConsistent == 0 {
		t.Errorf("total ConsistentCount across all 9 parties = 0, want > 0")
	}
	if totalSplit == 0 {
		t.Errorf("total SplitCount across all 9 parties = 0, want > 0")
	}
}
