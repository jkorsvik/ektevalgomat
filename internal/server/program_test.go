package server

import (
	"fmt"
	"html"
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

func TestPartyProgramUnifiedFourReceiptsAllNineParties(t *testing.T) {
	ds := data.Store
	penger := buildPengerView(ds, SnapshotDate)
	pengerByID := map[string]pengerLatest{}
	for _, p := range penger.Latest {
		pengerByID[p.ID] = p
	}
	personer := buildPersonerView(ds, SnapshotDate)
	seatsByParty := map[string]int{}
	vervByParty := map[string]int{}
	for _, p := range personer.People {
		seatsByParty[p.PartyID]++
		vervByParty[p.PartyID] += p.VervCount
	}
	frames := data.BudgetFrames2027Data()

	srv := newTestServer()
	for _, party := range ds.Parties {
		body := html.UnescapeString(bodyOf(t, srv, "/parti/"+party.ID))
		if strings.Contains(body, "samlet utgiftsramme") {
			t.Errorf("/parti/%s must NEVER contain \"samlet utgiftsramme\"", party.ID)
		}

		// 1. Partipenger (SSB) receipt
		fin := pengerByID[party.ID]
		for _, want := range []string{
			"Partipenger (SSB)",
			fin.Income,
			fin.StateShare + " %",
			fin.ContribShare + " %",
			`href="/penger"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("/parti/%s missing money receipt %q", party.ID, want)
			}
		}

		// 2. Åpenhet og lobby (utsagn-01..05) receipt
		if !strings.Contains(body, "Åpenhet og lobby") {
			t.Errorf("/parti/%s missing transparency receipt heading", party.ID)
		}
		for n := 1; n <= 5; n++ {
			wantHref := fmt.Sprintf(`href="/utsagn/%d"`, n)
			if !strings.Contains(body, wantHref) {
				t.Errorf("/parti/%s missing transparency link %s", party.ID, wantHref)
			}
		}

		// 3. Statsbudsjettet 2027 receipt
		colKey := party.ID
		if _, ok := frames.Totals.Values[party.ID]; !ok {
			colKey = "vedtatt"
		}
		spendKr, revKr := budget2027AreaSplit(frames, colKey)
		for _, want := range []string{
			"Statsbudsjettet 2027",
			formatMrdRounded(spendKr),
			formatMrdRounded(revKr),
			formatMrdAmountRounded(frames.Totals.Values[colKey].AmountKr),
			`href="/budsjett"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("/parti/%s missing 2027 budget receipt %q", party.ID, want)
			}
		}

		// 4. Representanter og verv receipt
		for _, want := range []string{
			"Representanter og verv",
			fmt.Sprintf("%d representant", seatsByParty[party.ID]),
			fmt.Sprintf("%d verv", vervByParty[party.ID]),
			`href="/personer`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("/parti/%s missing people/verv receipt %q", party.ID, want)
			}
		}

		// 5. Compare link with distinct default partner
		partner := defaultComparePartner(party.ID)
		if partner == party.ID {
			t.Errorf("defaultComparePartner(%q) returned itself", party.ID)
		}
		wantCompareHref := fmt.Sprintf(`href="/sammenlign?a=%s&b=%s"`, party.ID, partner)
		if !strings.Contains(body, wantCompareHref) {
			t.Errorf("/parti/%s missing compare link %s", party.ID, wantCompareHref)
		}
		wantCompareLabel := fmt.Sprintf("Sammenlign %s med et annet parti", party.Short)
		if !strings.Contains(body, wantCompareLabel) {
			t.Errorf("/parti/%s missing compare CTA label %q", party.ID, wantCompareLabel)
		}
	}
}
