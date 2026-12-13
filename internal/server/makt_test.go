package server

import (
	"html"
	"html/template"
	"log/slog"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/web"
)

func getMakt(t *testing.T) string {
	t.Helper()
	h := New(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/makt", nil))
	if w.Code != 200 {
		t.Fatalf("/makt answered %d, want 200", w.Code)
	}
	return html.UnescapeString(w.Body.String())
}

// The page claims to render three indexes, so each is recomputed here. The seats
// column is the load-bearing one: it is the denominator for every "N of 9 parties"
// claim on the site.
func TestMaktRendersSeatsAndProposalsPerParty(t *testing.T) {
	body := squash(getMakt(t))
	seats := data.SeatCounts()
	proposals := data.ProposalsPerParty()

	for _, id := range data.SeatRanking() {
		short, full := "", ""
		for _, p := range data.Store.Parties {
			if p.ID == id {
				short, full = p.Short, p.Name
			}
		}
		if short == "" || full == "" {
			t.Fatalf("party %s has no name", id)
		}
		// Anchor on the full name in the row's title attribute. A short name like
		// "H" or "V" occurs all over the page, so searching for it found the wrong
		// place and this test failed on correct output.
		marker := `title="` + full + `"`
		row := strings.Index(body, marker)
		if row < 0 {
			t.Errorf("party %s (%s) is missing from /makt", id, full)
			continue
		}
		end := row + 160
		if end > len(body) {
			end = len(body)
		}
		window := body[row:end]
		if !strings.Contains(window, short) {
			t.Errorf("party %s: short name %q not in its row", id, short)
		}
		// The row must carry both numbers. Checking them separately would pass on a
		// page that printed the right seats beside the wrong proposals.
		if !strings.Contains(window, itoa(seats[id])) {
			t.Errorf("party %s: seats %d not in its row", id, seats[id])
		}
		if !strings.Contains(window, itoa(proposals[id])) {
			t.Errorf("party %s: proposals %d not in its row", id, proposals[id])
		}
	}
	if !strings.Contains(body, itoa(data.SeatTotal())) {
		t.Errorf("page does not state the %d seats in total", data.SeatTotal())
	}
	if !strings.Contains(body, itoa(len(data.Proposals()))) {
		t.Errorf("page does not state the %d proposals", len(data.Proposals()))
	}
}

// The share is derived from the seats, so it must follow them.
func TestMaktSeatSharesAreDerived(t *testing.T) {
	body := squash(getMakt(t))
	total := data.SeatTotal()
	if total != 169 {
		t.Fatalf("seat total is %d, the Storting has 169", total)
	}
	for id, n := range data.SeatCounts() {
		want := percent(100 * float64(n) / float64(total))
		if !strings.Contains(body, want+" %") {
			t.Errorf("party %s: seat share %s %% is missing", id, want)
		}
	}
}

// The audits are the control on the rest. Every report the index holds must be on
// the page, with its date and a working link.
func TestMaktRendersEveryAudit(t *testing.T) {
	body := squash(getMakt(t))
	for _, r := range data.AuditReports() {
		if !strings.Contains(body, r.Title) {
			t.Errorf("audit %q is missing", r.Title)
		}
		if !strings.Contains(body, r.Published) {
			t.Errorf("audit %q: date %s is missing", r.Title, r.Published)
		}
		if !strings.Contains(body, r.URL) {
			t.Errorf("audit %q: link is missing", r.Title)
		}
	}
}

// The edges of the map are stated on the page, not only in the data. A reader who
// does not know about the limits would assume the gaps are omissions.
func TestMaktStatesTheEdgesOfTheMap(t *testing.T) {
	body := squash(getMakt(t))
	committee, ok := data.CommitteeMembershipRefusal()
	if !ok {
		t.Fatal("no committee refusal in the data")
	}
	archive, ok := data.AuditArchiveRefusal()
	if !ok {
		t.Fatal("no archive refusal in the data")
	}
	ci := data.CommitteeSummary()
	rosters := data.CommitteeRosters()
	seats := 0
	for _, r := range rosters {
		seats += len(r.Members)
	}
	audits := data.AuditReports()
	rrCount := 0
	for _, a := range audits {
		if strings.Contains(a.URL, "riksrevisjonen.no") {
			rrCount++
		}
	}

	for _, want := range []string{
		"Komitéplasser",
		"Revisjonsarkivet",
		"kildens grense",
		"fremsatte representantforslag",
		"Stortingets eksport-API",
		itoa(len(rosters)) + " komiteer",
		itoa(seats) + " plasser",
		"/personer",
		"øyeblikksbilde",
		itoa(rrCount) + " siste rapportene",
		"Riksrevisjonens nettside",
		"Dokument 3",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not state %q", truncate(want, 60))
		}
	}
	if len(ci.Unpublished) > 0 && !strings.Contains(body, itoa(len(ci.Unpublished))) {
		t.Errorf("page does not mention %d unpublished committee bodies", len(ci.Unpublished))
	}
	for _, banned := range []string{
		"fremmede representantforslag",
		"not collected",
		"requires JavaScript",
		"export API",
		committee.Reason,
		archive.Reason,
	} {
		if strings.Contains(body, banned) {
			t.Errorf("page still contains leaked/wrong text %q", truncate(banned, 60))
		}
	}
}

// TestMaktRendersHemicycleAndPairedBars checks that the 169-seat SVG hemicycle
// renders one <circle> per Stortinget seat, colored by party, and that the paired
// seat-vs-proposal bar chart renders for every party.
func TestMaktRendersHemicycleAndPairedBars(t *testing.T) {
	raw := getMakt(t)
	seats := data.SeatCounts()
	total := data.SeatTotal()
	if got := strings.Count(raw, `class="hemicycle-seat `); got != total {
		t.Errorf("hemicycle renders %d seat circles, want %d", got, total)
	}
	for id, n := range seats {
		cls := `class="hemicycle-seat seat-` + id + `"`
		if got := strings.Count(raw, cls); got != n {
			t.Errorf("party %s: %d hemicycle circles, want %d", id, got, n)
		}
	}
	if got := strings.Count(raw, `class="viz-paired-row"`); got != len(seats) {
		t.Errorf("paired bar chart renders %d rows, want %d", got, len(seats))
	}
}

// TestBuildHemicycleSeatsPlacesRodtLeftmost ensures the parliamentary left-to-right
// order uses canonical party ID "rodt" (not "r") so Rødt sits on the far left
// instead of falling into the unknown-party fallback on the far right, and that
// any unknown fallback party keys are ordered deterministically.
func TestBuildHemicycleSeatsPlacesRodtLeftmost(t *testing.T) {
	short := map[string]string{}
	for _, p := range data.Store.Parties {
		short[p.ID] = p.Short
	}
	seats := data.SeatCounts()
	rodtSeats := seats["rodt"]
	if rodtSeats == 0 {
		t.Fatal("expected Rødt to hold at least 1 seat")
	}
	got := buildHemicycleSeats(seats, short)
	if len(got) != data.SeatTotal() {
		t.Fatalf("buildHemicycleSeats returned %d seats, want %d", len(got), data.SeatTotal())
	}
	for i := 0; i < rodtSeats; i++ {
		if got[i].Party != "rodt" {
			t.Fatalf("leftmost seat %d belongs to %q, want %q", i, got[i].Party, "rodt")
		}
		if got[i].Short != "R" {
			t.Errorf("leftmost seat %d short label = %q, want %q", i, got[i].Short, "R")
		}
	}
	frpSeats := seats["frp"]
	for i := len(got) - frpSeats; i < len(got); i++ {
		if got[i].Party != "frp" {
			t.Fatalf("rightmost seat %d belongs to %q, want %q", i, got[i].Party, "frp")
		}
	}

	// Unknown fallback keys must be ordered deterministically regardless of map iteration order.
	fallbackSeats := map[string]int{"rodt": 1, "zeta": 2, "alpha": 2, "mid": 1}
	fallbackShort := map[string]string{"rodt": "R", "zeta": "Z", "alpha": "A", "mid": "M"}
	wantOrder := []string{"rodt", "alpha", "alpha", "mid", "zeta", "zeta"}
	for run := 0; run < 20; run++ {
		hs := buildHemicycleSeats(fallbackSeats, fallbackShort)
		if len(hs) != len(wantOrder) {
			t.Fatalf("got %d seats, want %d", len(hs), len(wantOrder))
		}
		for i, want := range wantOrder {
			if hs[i].Party != want {
				t.Fatalf("run %d seat %d = %q, want %q", run, i, hs[i].Party, want)
			}
		}
	}
}

func TestMaktRendersCommitteeHearingsAndTopOrganisations(t *testing.T) {
	raw := getMakt(t)
	body := squash(raw)

	if !strings.Contains(body, "Hvem møter i Stortingets høringer?") {
		t.Error(`/makt missing heading "Hvem møter i Stortingets høringer?"`)
	}
	if strings.Contains(raw, `"tekst"`) {
		t.Error(`/makt must never render raw "tekst" field`)
	}
	topOrgs := data.TopHearingOrganisations(10)
	if len(topOrgs) != 10 {
		t.Fatalf("TopHearingOrganisations(10) len = %d, want 10", len(topOrgs))
	}
	for _, org := range topOrgs {
		if !strings.Contains(body, org.Organisation) {
			t.Errorf("/makt missing top hearing organisation %q", org.Organisation)
		}
	}
	committees := data.CommitteeHearingStats()
	if len(committees) < 10 {
		t.Fatalf("CommitteeHearingStats() len = %d, want >= 10", len(committees))
	}
	for _, c := range committees {
		if !strings.Contains(body, c.Komite) {
			t.Errorf("/makt missing committee %q in hearing counts", c.Komite)
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func TestMaktOralAndWrittenHearingsAndAccurateAuditSessionCopy(t *testing.T) {
	raw := getMakt(t)
	body := squash(raw)
	hs := data.HearingsSummary()

	// Both oral and written hearing metrics must be shown distinctly, plus combined 743 orgs and 106 HTTP 500 gap.
	for _, want := range []string{
		itoa(hs.OralHearings) + " høringer med muntlig høringsprogram",
		thousands(hs.OralAppearances) + " muntlige høringsopptredener",
		thousands(hs.OralOrgs) + " ulike organisasjoner",
		itoa(hs.HearingsWithWritten) + " høringer med publiserte skriftlige innspill",
		thousands(hs.Submissions) + " skriftlige innspill",
		thousands(hs.WrittenOrgs) + " ulike organisasjoner",
		thousands(hs.CombinedOrgs) + " samlet ulike organisasjoner",
		itoa(hs.HearingsHTTP500NoData) + " høringer mangler skriftlig innspillsliste",
		"HTTP 500",
		"Muntlig",
		"Skriftlig",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/makt missing oral/written hearing datum %q", want)
		}
	}

	// Accurate 10 riksrevisjonen.no + 11 Stortinget Dokument 3 split in Riksrevisjonen intro.
	for _, want := range []string{
		"10 siste rapporter fra riksrevisjonen.no",
		"11 Dokument 3-saker fra Stortinget",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/makt Riksrevisjonen section missing %q", want)
		}
	}

	// Accurate distinction between 2025-2026 representative roster, 2026-2027 committees, and multi-session proposals.
	for _, want := range []string{
		"Representantliste 2025-2026",
		"2026-2027 og 2025-2026",
		"Komiteer og høringer 2026-2027",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/makt missing session distinction %q", want)
		}
	}
}

func TestMaktSingularHearingAndAuditInflections(t *testing.T) {
	tmpl := template.Must(template.New("makt.html.tmpl").Funcs(template.FuncMap{
		"year":              currentYear,
		"asset":             withVersion,
		"coreNav":           coreNavLinks,
		"isNavDropdownPath": isNavDropdownPath,
		"exploreMenu":       exploreMenuGroups,
		"metaNav":           metaNavLinks,
		"explore":           exploreInfo,
	}).ParseFS(web.Templates, "templates/makt.html.tmpl", "templates/partials.tmpl"))

	vm := withMaktInflections(maktView{
		Meta:                       meta("Makt", "Makt", "/makt"),
		SnapshotDate:               SnapshotDate,
		Session:                    "2025-2026",
		AuditCount:                 2,
		RiksrevisjonenCount:        1,
		StortingetAuditCount:       1,
		HearingSession:             "2026-2027",
		HearingCount:               1,
		HearingWithOralCount:       1,
		HearingOralAppearances:     "1",
		HearingOralAppearancesRaw:  1,
		HearingOralOrgCount:        "1",
		HearingOralOrgCountRaw:     1,
		HearingWithSubsCount:       1,
		HearingHTTP500Count:        1,
		HearingSubmissionCount:     "1",
		HearingSubmissionCountRaw:  1,
		HearingOrgCount:            "1",
		HearingOrgCountRaw:         1,
		HearingCombinedOrgCount:    "1",
		HearingCombinedOrgCountRaw: 1,
	})

	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "makt.html.tmpl", vm); err != nil {
		t.Fatalf("execute makt.html.tmpl: %v", err)
	}
	plain := squash(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(html.UnescapeString(buf.String()), " "))
	for _, bad := range []string{
		"1 muntlige høringsopptredener",
		"1 ulike organisasjoner",
		"1 skriftlige innspill",
		"1 høringer",
		"1 komitéhøringer",
		"1 siste rapporter",
		"1 Dokument 3-saker",
	} {
		if strings.Contains(plain, bad) {
			t.Errorf("makt.html.tmpl with count=1 rendered ungrammatical %q", bad)
		}
	}
	for _, want := range []string{
		"1 muntlig høringsopptreden",
		"1 ulik organisasjon",
		"1 samlet ulik organisasjon",
		"1 skriftlig innspill",
		"1 komitéhøring",
		"1 rapport fra riksrevisjonen.no",
		"1 Dokument 3-sak",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("makt.html.tmpl with count=1 missing singular %q", want)
		}
	}
}
