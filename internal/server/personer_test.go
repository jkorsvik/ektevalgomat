package server

import (
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/web"
)

func TestPersonerPageRenders(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/personer", nil))
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		"<h1>Personer</h1>",
		"Stortingsrepresentant",
		"Utsagn per " + SnapshotDate,
		"ikke avsluttet i registeret",
		"Vervregisteret ajourført " + data.VervSnapshotDate(),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/personer is missing %q", want)
		}
	}
}

// Every person on disk must reach the page: a record the page cannot show is
// not an overview.
func TestPersonerPageShowsEveryRecord(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/personer", nil))
	body := w.Body.String()

	// Names are rendered in the first cell of each person's row group.
	missing := 0
	for _, p := range data.People() {
		if !strings.Contains(body, p.Name) {
			missing++
			if missing <= 3 {
				t.Errorf("person %s is not on /personer", p.ID)
			}
		}
	}
	if missing > 3 {
		t.Errorf("%d records missing from /personer", missing)
	}

	// The role count in the lede must equal the roles actually rendered as rows.
	view := buildPersonerView(data.Store, SnapshotDate)
	if view.RoleTotal != len(data.People())+countExtraRoles() {
		t.Errorf("RoleTotal %d does not match the rendered role rows", view.RoleTotal)
	}
}

func countExtraRoles() int {
	extra := 0
	for _, p := range data.People() {
		extra += len(p.Roles) - 1
	}
	return extra
}

// The register's snapshot date is not a role start and the page must say so.
func TestSnapshotDatesAreLabelled(t *testing.T) {
	view := buildPersonerView(data.Store, SnapshotDate)
	snap, dated := 0, 0
	for _, p := range view.People {
		for _, r := range p.Roles {
			if r.Snapshot {
				snap++
			} else {
				dated++
			}
		}
	}
	if snap == 0 {
		t.Fatal("no role carries the register snapshot; the label path is untested")
	}
	if dated == 0 {
		t.Fatal("no role carries a date the register stated; date extraction is dead")
	}
}

// The register comparison is the only place the page can say what changed
// rather than what is. It must appear when two editions were compared, and it
// must not claim a date the register does not state.
func TestRegisterHistorySection(t *testing.T) {
	hist := data.RegisterHistoryDiff()
	if len(hist.ComparedBetween) != 2 {
		t.Skip("no two register editions compared in this build")
	}
	h := New(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/personer", nil))
	body := w.Body.String()

	for _, want := range []string{
		"Verv som er borte siden " + hist.ComparedBetween[0],
		hist.ComparedBetween[1],
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/personer is missing %q", want)
		}
	}
	if hist.Counts.RolesEnded == 0 {
		t.Error("history has no ended roles; the comparison produced nothing")
	}
	// The wording must not turn the comparison into a claim about a date the
	// register never published.
	if strings.Contains(body, "tok slutt ") {
		t.Error("the page claims an end date the register does not state")
	}
}

// The party table must be deterministic. Sorting on count alone left equal
// counts in map-iteration order, so the table reshuffled on every request.
func TestPartyTableOrderIsDeterministic(t *testing.T) {
	first := buildPersonerView(data.Store, SnapshotDate).Parties
	for i := 0; i < 5; i++ {
		again := buildPersonerView(data.Store, SnapshotDate).Parties
		for j := range first {
			if first[j] != again[j] {
				t.Fatalf("party order changed between builds at %d: %v vs %v", j, first[j], again[j])
			}
		}
	}
	for i := 1; i < len(first); i++ {
		if first[i-1].Count < first[i].Count {
			t.Errorf("party %s comes after a smaller count", first[i].Party)
		}
		if first[i-1].Count == first[i].Count && first[i-1].Party > first[i].Party {
			t.Errorf("ties not sorted by name: %s before %s", first[i-1].Party, first[i].Party)
		}
	}
}

// The vote sentence is the first thing on the site that says how one named person
// voted, so the wording has to match the numbers behind it. Absence is never
// mentioned: a missing row and an absent member are indistinguishable here.
func TestVoteSentenceStatesWhatTheNumbersSay(t *testing.T) {
	cases := []struct {
		voted, divisions, deviation int
		want                        string
	}{
		{45, 101, 0, "Stemte i 45 av 101 divisjoner der Stortinget førte navn. Aldri mot eget partis linje."},
		{45, 101, 1, "Stemte i 45 av 101 divisjoner der Stortinget førte navn. 1 gang mot eget partis linje."},
		{45, 101, 3, "Stemte i 45 av 101 divisjoner der Stortinget førte navn. 3 ganger mot eget partis linje."},
		{1234, 2000, 0, "Stemte i 1 234 av 2 000 divisjoner der Stortinget førte navn. Aldri mot eget partis linje."},
	}
	for _, c := range cases {
		if got := voteSentence(c.voted, c.divisions, c.deviation); got != c.want {
			t.Errorf("voteSentence(%d,%d,%d)\n got: %s\nwant: %s", c.voted, c.divisions, c.deviation, got, c.want)
		}
	}
}

// The page must carry the artefact's coverage, because a reader who sees "stemte
// i 45 av 101 divisjoner" needs to know that 101 is not every division held.
func TestPersonerPageStatesVoteCoverage(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/personer")
	if !strings.Contains(body, "Navngitte stemmer:") {
		t.Fatal("the page does not state how much of the vote record is per-person")
	}
	if !strings.Contains(body, "mot eget partis linje") && !strings.Contains(body, "Aldri mot eget partis linje") {
		t.Error("no representative carries a vote sentence at all")
	}
}

// Committee seats are a snapshot, so the wording must not read like a dated role,
// and a leader must be distinguishable from an ordinary member.
func TestCommitteeSentenceNamesSeatsAndRoles(t *testing.T) {
	// Order is the data layer's job (CommitteesForPerson puts the leader first);
	// this function only formats. The test feeds the order it would receive.
	seats := []data.CommitteeSeat{
		{CommitteeName: "Kontroll- og konstitusjonskomiteen", Role: "Leder"},
		{CommitteeName: "Finanskomiteen", Role: "Medlem"},
	}
	got := committeeSentence(seats)
	want := "Komité: Kontroll- og konstitusjonskomiteen (leder), Finanskomiteen."
	if got != want {
		t.Errorf("committeeSentence\n got: %s\nwant: %s", got, want)
	}
	if committeeSentence(nil) != "" {
		t.Error("a person with no seat must render nothing, not an empty label")
	}
}

// The page must name the bodies the source publishes no member list for. Silence
// about them would read as "nobody sits there".
func TestPersonerPageStatesCommitteeCoverageAndGaps(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/personer")
	if !strings.Contains(body, "Komitémedlemskap er hentet") {
		t.Fatal("the page does not say where committee membership comes from")
	}
	if !strings.Contains(body, "øyeblikksbilde") {
		t.Error("the page does not state that membership is a snapshot, not a dated role")
	}
	if !strings.Contains(body, "Uten publisert medlemsliste") {
		t.Error("the page does not name the bodies the source omits")
	}
}

func TestISODatePrefixAndShortGeneratedAtDoNotPanic(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"2026", "2026"},
		{"2026-12-08", "2026-12-08"},
		{"2026-12-08T10:00:00Z", "2026-12-08"},
	}
	for _, tc := range cases {
		if got := isoDatePrefix(tc.in); got != tc.want {
			t.Errorf("isoDatePrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	gotCommittee := formatCommitteeCoverage(data.CommitteeIndex{
		GeneratedAt: "",
		Committees:  []data.CommitteeRoster{{ID: "FIN", Name: "Finanskomiteen"}},
		Counts:      map[string]int{"memberships": 1},
	})
	if !strings.Contains(gotCommittee, "1 komiteer, 1 medlemskap") {
		t.Errorf("formatCommitteeCoverage with empty GeneratedAt = %q", gotCommittee)
	}

	gotVote := formatVoteCoverage(data.PersonVotes{
		GeneratedAt:        "2026",
		DivisionsChecked:   10,
		DivisionsWithRows:  5,
		RepresentativeRows: 50,
	})
	if !strings.Contains(gotVote, "bygget 2026.") {
		t.Errorf("formatVoteCoverage with short GeneratedAt = %q", gotVote)
	}
}

func TestPersonerFilterByQuery(t *testing.T) {
	srv := newTestServer()
	full := buildPersonerView(data.Store, SnapshotDate)
	if len(full.People) < 2 {
		t.Fatal("need at least 2 people to test filtering")
	}
	target := full.People[0]

	body := bodyOf(t, srv, "/personer?q="+strings.ReplaceAll(strings.ToLower(target.Name), " ", "+"))
	if !strings.Contains(body, target.Name) {
		t.Errorf("/personer?q= did not include matching person %q", target.Name)
	}
	if !strings.Contains(body, "Nullstill filter") {
		t.Error("/personer?q= is missing 'Nullstill filter' reset link")
	}
	if !strings.Contains(body, "Viser ") {
		t.Error("/personer?q= is missing result count ('Viser X av Y representanter')")
	}

	// Filtering by committee name (case-insensitive) must match committee members.
	bodyComm := bodyOf(t, srv, "/personer?q=finanskomiteen")
	if !strings.Contains(bodyComm, "Finanskomiteen") {
		t.Error("/personer?q=finanskomiteen did not return Finanskomiteen members")
	}
	if strings.Contains(bodyComm, "Viser 0 av ") {
		t.Error("/personer?q=finanskomiteen matched 0 people")
	}

	// Filtering by an organisation from a role must match that representative.
	var orgQuery, orgOwner string
	for _, p := range full.People {
		for _, r := range p.Roles {
			if len(r.Organisation) >= 6 && !strings.ContainsAny(r.Organisation, "&?=# ") {
				orgQuery = strings.ToLower(r.Organisation)
				orgOwner = p.Name
				break
			}
		}
		if orgQuery != "" {
			break
		}
	}
	if orgQuery != "" {
		bodyOrg := bodyOf(t, srv, "/personer?q="+orgQuery)
		if !strings.Contains(bodyOrg, orgOwner) {
			t.Errorf("/personer?q=%s did not include organisation holder %q", orgQuery, orgOwner)
		}
	}
}

func TestPersonerFilterByPartyAndCombined(t *testing.T) {
	srv := newTestServer()
	full := buildPersonerView(data.Store, SnapshotDate)

	// Pick the first party count.
	var wantParty partyCount
	for _, pc := range full.Parties {
		if pc.Count > 0 {
			wantParty = pc
			break
		}
	}
	if wantParty.ID == "" {
		t.Fatal("partyCount.ID is empty; party filter cannot select by party ID")
	}

	body := bodyOf(t, srv, "/personer?parti="+wantParty.ID)
	wantCount := strings.TrimSpace(strings.Join([]string{"Viser", strconv.Itoa(wantParty.Count), "av", strconv.Itoa(full.Total), "representanter"}, " "))
	if !strings.Contains(body, wantCount) {
		t.Errorf("/personer?parti=%s missing %q", wantParty.ID, wantCount)
	}
	if !strings.Contains(body, "Nullstill filter") {
		t.Error("/personer?parti= missing 'Nullstill filter'")
	}

	// Combined ?q=&parti= narrows further.
	var personInParty personRow
	for _, p := range full.People {
		if p.PartyID == wantParty.ID {
			personInParty = p
			break
		}
	}
	combined := bodyOf(t, srv, "/personer?parti="+wantParty.ID+"&q="+url.QueryEscape(personInParty.Name))
	if !strings.Contains(combined, personInParty.Name) {
		t.Errorf("combined filter did not contain %q", personInParty.Name)
	}
	if !strings.Contains(combined, "Viser 1 av ") {
		t.Errorf("combined exact-name filter did not narrow to 1 representative")
	}
}

func TestPersonerFilterEmptyMatchAndXSS(t *testing.T) {
	srv := newTestServer()

	empty := bodyOf(t, srv, "/personer?q=ingen-treffer-denne-strengen-9999")
	if !strings.Contains(empty, "Viser 0 av ") {
		t.Error("empty match state did not report 'Viser 0 av ...'")
	}
	if !strings.Contains(empty, "Nullstill filter") {
		t.Error("empty match state missing 'Nullstill filter'")
	}

	xssPayload := `"><script>alert(1)</script><img src=x onerror=alert(1)>`
	xssBody := bodyOf(t, srv, "/personer?q="+url.QueryEscape(xssPayload))
	if strings.Contains(xssBody, `<script>alert(1)</script>`) {
		t.Error("/personer reflected unescaped <script> tag from ?q=")
	}
	if strings.Contains(xssBody, `<img src=x onerror=alert(1)>`) {
		t.Error("/personer reflected unescaped <img> tag from ?q=")
	}
}

func TestPersonerStylingUsesRomDotAndStyledRoleOrg(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/personer")
	if strings.Contains(body, `class="party-tag bar-`) {
		t.Error("/personer still renders undefined .bar-* classes on .party-tag")
	}
	if !strings.Contains(body, `class="rom-dot rom-dot-`) {
		t.Error("/personer does not render .rom-dot .rom-dot-<party> identity dots")
	}
	if !strings.Contains(body, `/static/css/rommet.css`) {
		t.Error("/personer does not link /static/css/rommet.css for .rom-dot tokens")
	}
	vizCSS, err := fs.ReadFile(web.Static, "static/css/viz.css")
	if err != nil {
		t.Fatalf("read viz.css: %v", err)
	}
	if !strings.Contains(string(vizCSS), ".role-org") {
		t.Error("viz.css does not define styling for .role-org")
	}
}

func TestPersonerLinksEveryRepresentativeToDossier(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/personer")
	for _, p := range data.People() {
		wantHref := `href="/person/` + url.PathEscape(p.ID) + `"`
		if !strings.Contains(body, wantHref) {
			t.Errorf("/personer missing dossier link %s for %s", wantHref, p.ID)
			break
		}
	}
	for _, want := range []string{`href="/person/ABIR"`, `href="/person/B%C3%85H"`} {
		if !strings.Contains(body, want) {
			t.Errorf("/personer missing %s", want)
		}
	}
	// Summary activity metrics should appear cleanly in representative rows.
	if !strings.Contains(body, "forslag") || !strings.Contains(body, "spørsmål") {
		t.Error("/personer missing proposal/question summary counts on rows")
	}
}

func TestPersonerDiscoveryHighlightsAreFactualAndLinked(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/personer")
	if !strings.Contains(body, `class="personer-highlights"`) {
		t.Fatal("/personer missing .personer-highlights discovery block above the table")
	}
	// Highlights must appear above #representanter.
	hlIdx := strings.Index(body, `class="personer-highlights"`)
	tblIdx := strings.Index(body, `id="representanter"`)
	if hlIdx < 0 || tblIdx < 0 || hlIdx > tblIdx {
		t.Errorf("/personer highlights (idx=%d) must appear before #representanter (idx=%d)", hlIdx, tblIdx)
	}

	hlSection := body[hlIdx:tblIdx]
	for _, want := range []string{
		"Komitéledere",
		"Flest avvik fra eget partis linje",
		"Flest registrerte verv og selskapsinteresser",
		"Flest skriftlige spørsmål",
		`href="/person/PCF"`, // UFK chair Peter Frølich
		`href="/person/OBT"`, // Top deviation Ove Trellevik
		`href="/person/NA"`,  // Top verv/interests Nikolai Astrup
		`href="/person/EW"`,  // Top written questions Erlend Wiborg
		`href="/person/B%C3%85H"`,
	} {
		if !strings.Contains(hlSection, want) {
			t.Errorf("/personer discovery highlights missing %q", want)
		}
	}

	lowerHL := strings.ToLower(hlSection)
	for _, banned := range []string{"lojal", "illojal", "verst", "best", "skjult", "mistenkelig"} {
		if strings.Contains(lowerHL, banned) {
			t.Errorf("/personer discovery highlights contain subjective word %q", banned)
		}
	}
}

func TestPersonerSingularPluralInflections(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/personer")
	if !strings.Contains(body, "15 oppføringer (14 verv, 1 selskapsinteresse)") {
		t.Error("/personer TopVerv missing singular '15 oppføringer (14 verv, 1 selskapsinteresse)' for ISABUS")
	}
	if !strings.Contains(body, "1 skriftlig spørsmål") {
		t.Error("/personer missing singular '1 skriftlig spørsmål' (e.g. for ES)")
	}
	if strings.Contains(body, "1 selskapsinteresser") {
		t.Error("/personer rendered ungrammatical '1 selskapsinteresser'")
	}
	if strings.Contains(body, "· 1 skriftlige spørsmål") {
		t.Error("/personer rendered ungrammatical '· 1 skriftlige spørsmål'")
	}
}
