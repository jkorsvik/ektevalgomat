package server

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

func TestSammenlignDefaultAndQuickPairsZeroJS(t *testing.T) {
	srv := newTestServer()
	body := bodyOf(t, srv, "/sammenlign")

	if strings.Contains(body, "<script") {
		t.Error("/sammenlign must not require or embed <script> tags")
	}
	if strings.Contains(body, "samlet utgiftsramme") {
		t.Error("/sammenlign must NEVER call net rammesum \"samlet utgiftsramme\"")
	}

	for _, want := range []string{
		`action="/sammenlign"`,
		`method="get"`,
		`name="a"`,
		`name="b"`,
		"Sammenlign",
		"Arbeiderpartiet",
		"Høyre",
		`href="/sammenlign?a=ap&amp;b=h"`,
		`href="/sammenlign?a=frp&amp;b=sv"`,
		`href="/sammenlign?a=sp&amp;b=v"`,
		`href="/sammenlign?a=mdg&amp;b=rodt"`,
		`href="/sammenlign?a=h&amp;b=frp"`,
		`href="/sammenlign?a=ap&amp;b=sp"`,
		"Her skiller de lag",
		"Her står de på samme side",
		`href="/penger"`,
		`href="/budsjett"`,
		`href="/personer"`,
		`href="/stemmer"`,
		"Spørsmålet:",
		"Kilden:",
		"Det som mangler:",
		"Alle spørsmål",
		"Relaterte spørsmål:",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/sammenlign missing %q", want)
		}
	}
}

func TestSammenlignValidationDefaultsAndSamePartyHandling(t *testing.T) {
	srv := newTestServer()
	cases := []struct {
		name       string
		path       string
		wantA      string
		wantB      string
		wantNotice bool
	}{
		{"omitted defaults to ap vs h", "/sammenlign", "ap", "h", false},
		{"invalid both defaults to ap vs h", "/sammenlign?a=ugyldig&b=ingenting", "ap", "h", false},
		{"valid a invalid b picks distinct partner", "/sammenlign?a=mdg&b=ugyldig", "mdg", "h", false},
		{"valid a=h invalid b picks ap", "/sammenlign?a=h&b=ugyldig", "h", "ap", false},
		{"invalid a valid b=sv picks ap", "/sammenlign?a=ugyldig&b=sv", "ap", "sv", false},
		{"invalid a valid b=ap picks h", "/sammenlign?a=ugyldig&b=ap", "h", "ap", false},
		{"same party ap picks h with notice", "/sammenlign?a=ap&b=ap", "ap", "h", true},
		{"same party h picks ap with notice", "/sammenlign?a=h&b=h", "h", "ap", true},
		{"same party frp picks h with notice", "/sammenlign?a=frp&b=frp", "frp", "h", true},
		{"uppercase query params normalized", "/sammenlign?a=FRP&b=SV", "frp", "sv", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s returned %d, want 200", tc.path, w.Code)
			}
			body := w.Body.String()
			wantOptA := fmt.Sprintf(`name="a"`)
			if !strings.Contains(body, wantOptA) {
				t.Errorf("%s: missing select a", tc.path)
			}
			// Verify selected party names via buildSammenlignView directly as well.
			view := buildSammenlignView(data.Store, data.Votes(), parseQueryFromPath(t, tc.path), SnapshotDate)
			if view.PartyA.ID != tc.wantA || view.PartyB.ID != tc.wantB {
				t.Errorf("%s: got (%s, %s), want (%s, %s)", tc.path, view.PartyA.ID, view.PartyB.ID, tc.wantA, tc.wantB)
			}
			if tc.wantNotice && view.Notice == "" {
				t.Errorf("%s: expected calm notice when same party picked twice, got empty", tc.path)
			}
			if !tc.wantNotice && view.Notice != "" {
				t.Errorf("%s: unexpected notice %q", tc.path, view.Notice)
			}
			if tc.wantNotice && !strings.Contains(body, view.Notice) {
				t.Errorf("%s: rendered HTML missing notice %q", tc.path, view.Notice)
			}
		})
	}
}

func TestSammenlignMatchesStemmerPengerBudsjettPersonerAndStatements(t *testing.T) {
	ds := data.Store
	votes := data.Votes()
	stemmer := buildStemmerViewFromVotes(ds, votes, SnapshotDate)
	penger := buildPengerView(ds, SnapshotDate)
	personer := buildPersonerView(ds, SnapshotDate)
	frames := data.BudgetFrames2027Data()

	// Build lookup maps from canonical views so /sammenlign cannot drift from them.
	stemmerCell := map[string]matrixCell{}
	for _, row := range stemmer.Matrix {
		for _, cell := range row {
			if cell.A != "" && cell.B != "" && cell.A != cell.B {
				stemmerCell[cell.A+"|"+cell.B] = cell
			}
		}
	}
	pengerByID := map[string]pengerLatest{}
	for _, p := range penger.Latest {
		pengerByID[p.ID] = p
	}
	peopleByParty := map[string]int{}
	vervByParty := map[string]int{}
	for _, p := range personer.People {
		peopleByParty[p.PartyID]++
		vervByParty[p.PartyID] += p.VervCount
	}

	srv := newTestServer()
	pairs := [][2]string{
		{"ap", "h"},
		{"frp", "sv"},
		{"mdg", "rodt"},
		{"sp", "v"},
	}

	for _, pair := range pairs {
		aID, bID := pair[0], pair[1]
		path := fmt.Sprintf("/sammenlign?a=%s&b=%s", aID, bID)
		view := buildSammenlignView(ds, votes, parseQueryFromPath(t, path), SnapshotDate)
		body := html.UnescapeString(bodyOf(t, srv, path))

		// 1. Roll-call voting agreement must match /stemmer 100%.
		wantCell := stemmerCell[aID+"|"+bID]
		if !view.VoteAgreement.HasData || view.VoteAgreement.Pct != wantCell.Pct ||
			view.VoteAgreement.Agree != wantCell.Agree || view.VoteAgreement.Compared != wantCell.Compared {
			t.Errorf("%s: vote agreement = %+v, want Pct=%d Agree=%d Compared=%d",
				path, view.VoteAgreement, wantCell.Pct, wantCell.Agree, wantCell.Compared)
		}
		if !strings.Contains(body, fmt.Sprintf("%d %%", wantCell.Pct)) {
			t.Errorf("%s: HTML missing vote agreement %d %%", path, wantCell.Pct)
		}

		// 2. Statement breakdown counts must partition all ds.Statements cleanly.
		if got := view.AgreeCount + view.DisagreeCount + view.PartialCount; got != view.BothCodedCount {
			t.Errorf("%s: Agree(%d)+Disagree(%d)+Partial(%d) = %d, want BothCoded=%d",
				path, view.AgreeCount, view.DisagreeCount, view.PartialCount, got, view.BothCodedCount)
		}
		if got := view.BothCodedCount + view.UncomparedCount; got != len(ds.Statements) {
			t.Errorf("%s: BothCoded(%d)+Uncompared(%d) = %d, want %d statements",
				path, view.BothCodedCount, view.UncomparedCount, got, len(ds.Statements))
		}
		if view.BothCodedCount == 0 {
			t.Errorf("%s: BothCodedCount = 0", path)
		}
		if view.DisagreeCount > 0 {
			first := view.DisagreeRows[0]
			wantLink := fmt.Sprintf(`href="/utsagn/%d"`, first.Number)
			if !strings.Contains(body, wantLink) {
				t.Errorf("%s: missing clickable disagree link %s", path, wantLink)
			}
		}

		// 3. Partipenger must match /penger latest-year figures.
		for _, pid := range []string{aID, bID} {
			wantFin := pengerByID[pid]
			if !strings.Contains(body, wantFin.Income) {
				t.Errorf("%s: HTML missing %s income %q", path, pid, wantFin.Income)
			}
			if !strings.Contains(body, wantFin.StateSupport) {
				t.Errorf("%s: HTML missing %s state support %q", path, pid, wantFin.StateSupport)
			}
		}

		// 4. 2027 Budget deltas must match rammer2027.go exact helpers and never say "samlet utgiftsramme".
		if strings.Contains(body, "samlet utgiftsramme") {
			t.Errorf("%s: forbidden phrase \"samlet utgiftsramme\"", path)
		}
		for _, pid := range []string{aID, bID} {
			colKey := pid
			if _, ok := frames.Totals.Values[pid]; !ok {
				colKey = "vedtatt"
			}
			spendKr, revKr := budget2027AreaSplit(frames, colKey)
			wantSpend := formatMrdRounded(spendKr)
			wantRev := formatMrdRounded(revKr)
			wantNet := formatMrdAmountRounded(frames.Totals.Values[colKey].AmountKr)
			for _, want := range []string{wantSpend, wantRev, wantNet} {
				if !strings.Contains(body, want) {
					t.Errorf("%s: HTML missing %s 2027 budget figure %q", path, pid, want)
				}
			}
		}

		// 5. Transparency statements utsagn-01..05 and people/verv counts match /personer.
		for n := 1; n <= 5; n++ {
			wantHref := fmt.Sprintf(`href="/utsagn/%d"`, n)
			if !strings.Contains(body, wantHref) {
				t.Errorf("%s: missing transparency link %s", path, wantHref)
			}
		}
		if len(view.TransparencyRows) != 5 {
			t.Errorf("%s: got %d transparency rows, want 5", path, len(view.TransparencyRows))
		}
		for _, row := range view.TransparencyRows {
			cA := scoring.ComputeCell(ds, row.ID, aID)
			cB := scoring.ComputeCell(ds, row.ID, bID)
			if (cA.PartyPosition != nil) != row.HasPosA || (cB.PartyPosition != nil) != row.HasPosB {
				t.Errorf("%s %s: position presence mismatch", path, row.ID)
			}
		}
		if view.ReceiptsA.People.Seats != peopleByParty[aID] || view.ReceiptsA.People.VervCount != vervByParty[aID] {
			t.Errorf("%s: PartyA people/verv = (%d, %d), want (%d, %d)",
				path, view.ReceiptsA.People.Seats, view.ReceiptsA.People.VervCount, peopleByParty[aID], vervByParty[aID])
		}
		if view.ReceiptsB.People.Seats != peopleByParty[bID] || view.ReceiptsB.People.VervCount != vervByParty[bID] {
			t.Errorf("%s: PartyB people/verv = (%d, %d), want (%d, %d)",
				path, view.ReceiptsB.People.Seats, view.ReceiptsB.People.VervCount, peopleByParty[bID], vervByParty[bID])
		}
	}
}

func TestSammenlignOGCardSitemapAndFooterWiring(t *testing.T) {
	srv := newTestServer()

	// OG PNG card must return 200 image/png with valid 1200x630 dimensions.
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/og/side/sammenlign.png", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /og/side/sammenlign.png status = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("GET /og/side/sammenlign.png Content-Type = %q, want image/png", ct)
	}
	decodeAndCheckOGPNG(t, "/og/side/sammenlign.png", w.Body.Bytes())

	// Page meta references /og/side/sammenlign.png.
	body := bodyOf(t, srv, "/sammenlign")
	if !strings.Contains(body, siteBase+"/og/side/sammenlign.png") {
		t.Error("/sammenlign missing og:image pointing to /og/side/sammenlign.png")
	}

	// Footer links include /sammenlign.
	if !strings.Contains(body, `class="footer-links"`) || !strings.Contains(body, `<a href="/sammenlign">Sammenlign partier</a>`) {
		t.Error("footer-links missing /sammenlign link")
	}

	// Sitemap includes /sammenlign.
	sm := bodyOf(t, srv, "/sitemap.xml")
	if !strings.Contains(sm, "<loc>"+siteBase+"/sammenlign</loc>") {
		t.Error("/sitemap.xml missing /sammenlign")
	}
}

func parseQueryFromPath(t *testing.T, path string) map[string][]string {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	return req.URL.Query()
}
