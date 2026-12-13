package server

import (
	"fmt"
	"html"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/web"
)

func TestPersonDossierAll169SittingMPsRenderCleanly(t *testing.T) {
	ppl := data.People()
	if len(ppl) != 169 {
		t.Fatalf("len(data.People()) = %d, want 169", len(ppl))
	}
	repByID := make(map[string]data.Representative, len(ppl))
	for _, r := range data.Representatives() {
		repByID[r.ID] = r
	}

	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	seenCanon := map[string]string{}
	seenDesc := map[string]string{}
	seenTitles := map[string]string{}
	seenLabels := map[string]bool{}

	h1Re := regexp.MustCompile(`<h1[^>]*>([^<]*)</h1>`)
	canonRe := regexp.MustCompile(`<link rel="canonical" href="([^"]+)">`)
	descRe := regexp.MustCompile(`<meta name="description" content="([^"]*)">`)
	titleRe := regexp.MustCompile(`<title>([^<]+)</title>`)
	ogImgRe := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`)
	scriptRe := regexp.MustCompile(`(?is)<script\b[^>]*>`)
	dotDecRe := regexp.MustCompile(`>[-−]?[0-9]+\.[0-9]+<`)
	tableRe := regexp.MustCompile(`<table\b[^>]*class="[^"]*\bdata-table\b`)
	headingRe := regexp.MustCompile(`<h([1-6])\b[^>]*>`)
	copyBtnRe := regexp.MustCompile(`<button type="button" class="receipt-copy-btn" data-copy-fragment="dossier" data-copy-message="Lenke til representantsiden er kopiert\." aria-label="([^"]+)">Kopier lenke</button>`)
	styleAttrRe := regexp.MustCompile(`(?i)\bstyle\s*=`)
	onAttrRe := regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	badInterestRe := regexp.MustCompile(`(?:^|[^0-9])1 selskapsinteresser`)
	badExtraQRe := regexp.MustCompile(`(?:^|[^0-9])1 skriftlige spørsmålene`)
	badHistDevRe := regexp.MustCompile(`(?:^|[^0-9])1 registrerte avvikene`)
	badHearingCountRe := regexp.MustCompile(`(?:^|[^0-9])1 høringer`)
	badOralCountRe := regexp.MustCompile(`(?:^|[^0-9])1 muntlige innlegg`)
	badWrittenCountRe := regexp.MustCompile(`(?:^|[^0-9])1 skriftlige innspill`)

	for _, p := range ppl {
		escaped := url.PathEscape(p.ID)
		path := "/person/" + escaped
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", path, ct)
		}

		body := w.Body.String()
		rep, hasRep := repByID[p.ID]
		if !hasRep {
			t.Fatalf("missing Representative record for %s", p.ID)
		}
		wantName := rep.FirstName + " " + rep.LastName

		// 1. Exactly one H1 naming the politician cleanly (First Last), not site-title.
		if n := strings.Count(body, "<h1"); n != 1 {
			t.Errorf("%s: got %d <h1> elements, want 1", path, n)
		}
		if strings.Contains(body, `<h1 class="site-title"`) {
			t.Errorf("%s: site-title uses <h1>", path)
		}
		if m := h1Re.FindStringSubmatch(body); m == nil || strings.TrimSpace(m[1]) != wantName {
			t.Errorf("%s: <h1> = %v, want %q", path, m, wantName)
		}

		// 2. Valid heading hierarchy (h1 -> h2 -> h3, no skipped levels).
		var levels []int
		for _, hm := range headingRe.FindAllStringSubmatch(body, -1) {
			levels = append(levels, int(hm[1][0]-'0'))
		}
		if len(levels) < 5 || levels[0] != 1 {
			t.Errorf("%s: unexpected heading sequence %v", path, levels)
		} else {
			for i := 1; i < len(levels); i++ {
				if levels[i]-levels[i-1] > 1 {
					t.Errorf("%s: skipped heading level h%d -> h%d in %v", path, levels[i-1], levels[i], levels)
				}
			}
		}

		// 3. Unique canonical, title, description, and og:image.
		wantCanon := siteBase + path
		if cm := canonRe.FindStringSubmatch(body); cm == nil || cm[1] != wantCanon {
			t.Errorf("%s: canonical = %v, want %q", path, cm, wantCanon)
		} else {
			if prev, dup := seenCanon[cm[1]]; dup {
				t.Errorf("%s and %s share canonical %q", prev, path, cm[1])
			}
			seenCanon[cm[1]] = path
		}

		wantOG := siteBase + "/og/person/" + escaped + ".png"
		if om := ogImgRe.FindStringSubmatch(body); om == nil || om[1] != wantOG {
			t.Errorf("%s: og:image = %v, want %q", path, om, wantOG)
		}

		if tm := titleRe.FindStringSubmatch(body); tm == nil {
			t.Errorf("%s: missing <title>", path)
		} else {
			if prev, dup := seenTitles[tm[1]]; dup {
				t.Errorf("%s and %s share <title> %q", prev, path, tm[1])
			}
			seenTitles[tm[1]] = path
		}

		if dm := descRe.FindStringSubmatch(body); dm == nil {
			t.Errorf("%s: missing meta description", path)
		} else {
			d := dm[1]
			if len([]rune(d)) < 40 || len([]rune(d)) > 200 {
				t.Errorf("%s: description rune length %d out of [40, 200]: %q", path, len([]rune(d)), d)
			}
			if prev, dup := seenDesc[d]; dup {
				t.Errorf("%s and %s share meta description %q", prev, path, d)
			}
			seenDesc[d] = path
		}

		// 4. Identity pills: party link, constituency, seat badge.
		if !strings.Contains(body, `href="/parti/`+p.PartyID+`"`) {
			t.Errorf("%s: missing party link /parti/%s", path, p.PartyID)
		}
		if !strings.Contains(body, html.EscapeString(rep.County)) {
			t.Errorf("%s: missing constituency %q", path, rep.County)
		}
		if !strings.Contains(body, "Stortingsrepresentant") && !strings.Contains(body, "Vararepresentant") {
			t.Errorf("%s: missing representative seat badge", path)
		}

		// 5. Share bar with id="dossier", data-copy-fragment="dossier", unique aria-label, live status.
		if !strings.Contains(body, `id="dossier"`) {
			t.Errorf("%s: missing id=\"dossier\" target", path)
		}
		bm := copyBtnRe.FindStringSubmatch(body)
		if bm == nil {
			t.Errorf("%s: missing Kopier lenke button targeting dossier", path)
		} else {
			if seenLabels[bm[1]] {
				t.Errorf("%s: duplicate copy button aria-label %q", path, bm[1])
			}
			seenLabels[bm[1]] = true
		}
		if !strings.Contains(body, `aria-live="polite"`) || !strings.Contains(body, `data-copy-status`) {
			t.Errorf("%s: missing aria-live=\"polite\" [data-copy-status] status region", path)
		}

		// 6. Strict CSP: only versioned receipt-copy.js, no inline style= or on*=.
		scripts := scriptRe.FindAllString(body, -1)
		if len(scripts) != 1 || !strings.Contains(scripts[0], `/static/js/receipt-copy.js?v=`) {
			t.Errorf("%s: unexpected <script> tags: %v", path, scripts)
		}
		if styleAttrRe.MatchString(body) {
			t.Errorf("%s: contains inline style=", path)
		}
		if onAttrRe.MatchString(body) {
			t.Errorf("%s: contains inline on*=", path)
		}

		// 7. Table scroll wrapping, Norwegian comma formatting, zero privacy/speculation leaks.
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if tableRe.MatchString(line) {
				prev := ""
				if i > 0 {
					prev = lines[i-1]
				}
				if !strings.Contains(prev, `class="table-scroll"`) {
					t.Errorf("%s: line %d <table class=\"data-table\"> not immediately inside .table-scroll", path, i+1)
				}
			}
		}
		if found := dotDecRe.FindAllString(body, -1); len(found) > 0 {
			t.Errorf("%s: prints dot decimal(s): %v", path, found)
		}
		// Check editorial sections (hero, connections, votes, party context) for speculative words
		// without tripping on verbatim Stortinget written-question titles ("mistenkelige transaksjoner", "overstige").
		editorialBody := body
		if qStart := strings.Index(body, `id="forslag-og-sporsmal"`); qStart >= 0 {
			if qEnd := strings.Index(body[qStart:], `id="uttalelser-og-parti"`); qEnd >= 0 {
				editorialBody = body[:qStart] + body[qStart+qEnd:]
			}
		}
		lowerEditorial := strings.ToLower(html.UnescapeString(editorialBody))
		for _, banned := range []string{"illojal", "skjult motiv", "tok slutt ", "beste representant", "verste representant"} {
			if strings.Contains(lowerEditorial, banned) {
				t.Errorf("%s: contains speculative/forbidden phrase %q", path, banned)
			}
		}
		for _, leaked := range []string{"ContributorAddress", "foedselsdato", `"tekst"`} {
			if strings.Contains(body, leaked) {
				t.Errorf("%s: leaked forbidden field %q", path, leaked)
			}
		}
		lowerBody := strings.ToLower(body)
		for _, leakedNote := range []string{"register states", "register snapshot"} {
			if strings.Contains(lowerBody, leakedNote) {
				t.Errorf("%s: leaked internal English source_note %q", path, leakedNote)
			}
		}
		if badInterestRe.MatchString(body) {
			t.Errorf("%s: plural '1 selskapsinteresser' should be singular '1 selskapsinteresse'", path)
		}
		if badExtraQRe.MatchString(body) {
			t.Errorf("%s: plural '1 skriftlige spørsmålene' should be singular", path)
		}
		if badHistDevRe.MatchString(body) {
			t.Errorf("%s: plural '1 registrerte avvikene' should use singular inflection", path)
		}
		if badHearingCountRe.MatchString(body) {
			t.Errorf("%s: plural '1 høringer' should be singular '1 høring'", path)
		}
		if badOralCountRe.MatchString(body) {
			t.Errorf("%s: plural '1 muntlige innlegg' should be singular '1 muntlig innlegg'", path)
		}
		if badWrittenCountRe.MatchString(body) {
			t.Errorf("%s: plural '1 skriftlige innspill' should be singular '1 skriftlig innspill'", path)
		}

		// 8. Unified footer landmark.
		if !strings.Contains(body, `<footer class="site">`) || !strings.Contains(body, `class="footer-links"`) {
			t.Errorf("%s: missing unified sitefooter", path)
		}
	}
}

func TestPersonDossierUTF8AndCaseInsensitiveLookupAnd404(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// ABIR exact and lowercase.
	for _, path := range []string{"/person/ABIR", "/person/abir"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, w.Code)
		}
		body := html.UnescapeString(w.Body.String())
		for _, want := range []string{
			"<h1>Abid Raja</h1>",
			"Raja, Abid",
			"Akershus",
			`/parti/v`,
			`https://ektevalgomat.no/person/ABIR`,
			"IPPFORB.com",
			"registrert 2026-12-12",
			"ikke avsluttet i registeret",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing %q", path, want)
			}
		}
	}

	// BÅH URL-encoded UTF-8 uppercase and lowercase.
	for _, path := range []string{"/person/B%C3%85H", "/person/b%C3%A5h"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, w.Code)
		}
		body := html.UnescapeString(w.Body.String())
		for _, want := range []string{
			"<h1>Bård Hoksrud</h1>",
			"Hoksrud, Bård",
			"Telemark",
			`/parti/frp`,
			`https://ektevalgomat.no/person/B%C3%85H`,
			"Landbruks- og matminister",
			"Bamble Kommunestyre",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing %q", path, want)
			}
		}
	}

	// Unknown / empty IDs return branded 404 HTML.
	for _, bad := range []string{"/person/UKJENT99", "/person/", "/person"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, bad, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", bad, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", bad, ct)
		}
		if !strings.Contains(w.Body.String(), "Siden finnes ikke") {
			t.Errorf("GET %s missing branded 404 heading", bad)
		}
	}
}

func TestPersonDossierConnectionsCommitteesHearingsAndHistory(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// ABIR sits on Finanskomiteen, UFK, and EØS.
	body := html.UnescapeString(bodyOf(t, h, "/person/ABIR"))
	hs := data.HearingsSummary()
	if hs.HearingsHTTP500NoData == 0 {
		t.Fatal("expected non-zero HearingsHTTP500NoData in test dataset")
	}
	for _, seat := range data.CommitteesForPerson("ABIR") {
		if !strings.Contains(body, seat.CommitteeName) {
			t.Errorf("/person/ABIR missing committee %q", seat.CommitteeName)
		}
		for _, org := range data.TopOrganisationsForCommittee(seat.CommitteeID, 8) {
			if !strings.Contains(body, org.Organisation) {
				t.Errorf("/person/ABIR missing committee %s top org %q", seat.CommitteeID, org.Organisation)
			}
		}
	}
	if !strings.Contains(body, "HTTP 500") || !strings.Contains(body, fmt.Sprintf("%d", hs.HearingsHTTP500NoData)) {
		t.Errorf("/person/ABIR missing honest HTTP 500 hearings coverage note")
	}

	// PAMB (Borgli, Pål Morten) has both ended and new entries in verv/history.json.
	hist := data.RegisterHistoryDiff()
	if len(hist.ComparedBetween) != 2 {
		t.Skip("no verv history comparison in dataset")
	}
	pambBody := html.UnescapeString(bodyOf(t, h, "/person/PAMB"))
	if !strings.Contains(pambBody, "sett 2026-10-30, borte innen 2026-12-12") {
		t.Error("/person/PAMB missing honest ended-verv phrasing 'sett 2026-10-30, borte innen 2026-12-12'")
	}
	if !strings.Contains(pambBody, "ny ved 2026-12-12") {
		t.Error("/person/PAMB missing honest new-verv phrasing 'ny ved 2026-12-12'")
	}
	if !strings.Contains(pambBody, "Sandnes Havn KF") {
		t.Error("/person/PAMB missing ended verv text 'Sandnes Havn KF'")
	}

	// ANDERI (Eriksen, Andreas Bjelland) has a new entry in verv/history.json.
	anderiBody := html.UnescapeString(bodyOf(t, h, "/person/ANDERI"))
	if !strings.Contains(anderiBody, "ny ved 2026-12-12") || !strings.Contains(anderiBody, "Parlamentarisk nestleder") {
		t.Error("/person/ANDERI missing new verv history entry")
	}
}

func TestPersonDossierVotesAndEmptyState(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// OBT (Ove Trellevik) has rich vote record with deviations.
	v, ok := data.PersonVotesFor("OBT")
	if !ok || v.Voted == 0 || v.Deviation == 0 {
		t.Fatal("expected OBT vote record with non-zero voted and deviation")
	}
	obtBody := html.UnescapeString(bodyOf(t, h, "/person/OBT"))
	for _, want := range []string{
		voteSentence(v.Voted, v.Divisions, v.Deviation),
		thousands(v.Voted),
		thousands(v.Divisions),
		thousands(v.For),
		thousands(v.Mot),
		thousands(v.Deviation),
		"Navngitte stemmer:",
	} {
		if !strings.Contains(obtBody, want) {
			t.Errorf("/person/OBT missing vote detail %q", want)
		}
	}
	for _, sess := range v.Sessions {
		if !strings.Contains(obtBody, sess) {
			t.Errorf("/person/OBT missing vote session %q", sess)
		}
	}

	// JANVES (Jan Christian Vestre) has no recorded roll-call vote rows and holds selskapsinteresse + statsrad.
	if _, ok := data.PersonVotesFor("JANVES"); ok {
		t.Fatal("expected JANVES to have no recorded rows in PersonVotesFor")
	}
	janBody := html.UnescapeString(bodyOf(t, h, "/person/JANVES"))
	if !strings.Contains(janBody, "Ingen navngitte stemmer") {
		t.Error("/person/JANVES missing honest empty-state message for unrecorded votes")
	}
	if strings.Contains(janBody, "0 av 0 divisjoner") {
		t.Error("/person/JANVES rendered fabricated '0 av 0 divisjoner'")
	}
	for _, want := range []string{"Helse- og omsorgsminister", "Vestre AS", "The Plus AS"} {
		if !strings.Contains(janBody, want) {
			t.Errorf("/person/JANVES missing %q", want)
		}
	}
}

func TestPersonDossierProposalsQuestionsEvidenceAndPartyContext(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// ABIR: proposals, questions, matched evidence with /utsagn/1#party-v, 2025 top 3 donors & links.
	rawAbirBody := bodyOf(t, h, "/person/ABIR")
	abirBody := html.UnescapeString(rawAbirBody)
	props := data.ProposalsForPerson("ABIR")
	if len(props) == 0 {
		t.Fatal("expected ABIR to have proposals")
	}
	firstPropURL := "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + props[0].ID
	if !strings.Contains(abirBody, firstPropURL) || !strings.Contains(abirBody, props[0].Title) {
		t.Errorf("/person/ABIR missing proposal link %s / title %q", firstPropURL, props[0].Title)
	}
	qs := data.QuestionsForPerson("ABIR")
	if len(qs) == 0 {
		t.Fatal("expected ABIR to have written questions")
	}
	if !strings.Contains(abirBody, qs[0].URL) || !strings.Contains(abirBody, qs[0].Title) {
		t.Errorf("/person/ABIR missing question link %s / title %q", qs[0].URL, qs[0].Title)
	}
	if !strings.Contains(abirBody, "/utsagn/1#party-v") {
		t.Error("/person/ABIR missing evidence link /utsagn/1#party-v")
	}
	donors := data.RegisterCentralDonors("v", "2025")
	if len(donors) < 3 {
		t.Fatal("expected at least 3 2025 donors for Venstre")
	}
	for _, d := range donors[:3] {
		if !strings.Contains(abirBody, d.ContributorName) {
			t.Errorf("/person/ABIR missing top 2025 Venstre donor %q", d.ContributorName)
		}
	}
	for _, link := range []string{
		`href="/penger#givere"`,
		`href="/parti/v"`,
		`href="/sagt-og-stemt?parti=v"`,
		`href="/sammenlign?a=v&amp;b=`,
	} {
		if !strings.Contains(rawAbirBody, link) {
			t.Errorf("/person/ABIR missing party context link %s", link)
		}
	}

	// BÅH has 19 written questions (>15): newest 15 visible, remainder inside collapsed <details>.
	bahQs := data.QuestionsForPerson("BÅH")
	if len(bahQs) <= 15 {
		t.Fatalf("expected BÅH to have >15 questions, got %d", len(bahQs))
	}
	bahBody := html.UnescapeString(bodyOf(t, h, "/person/B%C3%85H"))
	if !strings.Contains(bahBody, bahQs[0].Title) {
		t.Errorf("/person/BÅH missing newest question %q", bahQs[0].Title)
	}
	if !strings.Contains(bahBody, bahQs[len(bahQs)-1].Title) {
		t.Errorf("/person/BÅH missing oldest question %q", bahQs[len(bahQs)-1].Title)
	}
	qSecIdx := strings.Index(bahBody, `id="forslag-og-sporsmal"`)
	if qSecIdx < 0 {
		t.Fatal("/person/BÅH missing #forslag-og-sporsmal section")
	}
	qSection := bahBody[qSecIdx:]
	detailsIdx := strings.Index(qSection, `<details class="disclosure person-questions-more">`)
	if detailsIdx < 0 {
		t.Fatal("/person/BÅH missing collapsed <details class=\"disclosure person-questions-more\"> for questions beyond 15")
	}
	if strings.Contains(qSection, `<details class="disclosure person-questions-more" open`) {
		t.Error("/person/BÅH extra questions <details> must be collapsed by default")
	}
	// Question 15 (index 14) must appear before <details>, question 16 (index 15) inside <details>.
	pos15 := strings.Index(qSection, bahQs[14].Title)
	pos16 := strings.Index(qSection, bahQs[15].Title)
	if pos15 < 0 || pos15 > detailsIdx {
		t.Errorf("/person/BÅH question #15 should be directly visible before <details> (pos15=%d details=%d)", pos15, detailsIdx)
	}
	if pos16 < detailsIdx {
		t.Errorf("/person/BÅH question #16 should sit inside <details> (pos16=%d details=%d)", pos16, detailsIdx)
	}

	// Word-boundary actor guard: partial surname or split first/last must NEVER falsely match!
	falsePositiveCases := []struct {
		id        string
		forbidden string
	}{
		{"FES", "Ole Herman Sveian"},
		{"FES", "Maria Aasen-Svensrud"},
		{"ERLL", "Erlend Wiborg"},
		{"MOW", "Grete Wold"},
		{"MONNIL", "Marius Arion Nilsen"},
	}
	for _, tc := range falsePositiveCases {
		pBody := html.UnescapeString(bodyOf(t, h, "/person/"+url.PathEscape(tc.id)))
		secIdx := strings.Index(pBody, `id="uttalelser-og-parti"`)
		if secIdx < 0 {
			t.Fatalf("/person/%s missing #uttalelser-og-parti", tc.id)
		}
		if strings.Contains(pBody[secIdx:], tc.forbidden) {
			t.Errorf("/person/%s falsely matched evidence actor containing %q", tc.id, tc.forbidden)
		}
	}
}

func TestPersonHelpersLookupMetaAndWordBoundaryMatching(t *testing.T) {
	if p, ok := lookupPerson("båh"); !ok || p.ID != "BÅH" {
		t.Errorf("lookupPerson(\"båh\") = (%v, %v), want BÅH", p.ID, ok)
	}
	if _, ok := lookupPerson(""); ok {
		t.Error("lookupPerson(\"\") should return false")
	}
	if _, ok := lookupPerson("UKJENT99"); ok {
		t.Error("lookupPerson(\"UKJENT99\") should return false")
	}

	bah, _ := data.PersonByID("BÅH")
	frp, _ := data.Store.Party("frp")
	pm := personMeta(bah, frp, "Telemark")
	if pm.Canonical != siteBase+"/person/B%C3%85H" {
		t.Errorf("personMeta Canonical = %q, want %q", pm.Canonical, siteBase+"/person/B%C3%85H")
	}
	if pm.Image != siteBase+"/og/person/B%C3%85H.png" {
		t.Errorf("personMeta Image = %q, want %q", pm.Image, siteBase+"/og/person/B%C3%85H.png")
	}

	sve := data.Person{ID: "FES", Name: "Sve, Frank Edvard"}
	if evidenceMatchesPerson(data.Evidence{Actor: "Rødt (Ole Herman Sveian, energi- og miljøkomiteen)"}, sve, "Frank Edvard Sve") {
		t.Error("evidenceMatchesPerson falsely matched surname prefix Sve in Sveian")
	}
	if !evidenceMatchesPerson(data.Evidence{Actor: "Fremskrittspartiet (Frank Edvard Sve)"}, sve, "Frank Edvard Sve") {
		t.Error("evidenceMatchesPerson failed to match exact First Last")
	}
	if !evidenceMatchesPerson(data.Evidence{Actor: "Fremskrittspartiet (Sve, Frank Edvard)"}, sve, "Frank Edvard Sve") {
		t.Error("evidenceMatchesPerson failed to match exact Last, First")
	}

	boundaryCases := []struct {
		haystack string
		needle   string
		want     bool
	}{
		{"Fremskrittspartiet (Frank Edvard Sveian)", "Frank Edvard Sve", false},
		{"Fremskrittspartiet (XFrank Edvard Sve)", "Frank Edvard Sve", false},
		{"Frank Edvard Sveian og Frank Edvard Sve", "Frank Edvard Sve", true},
		{"Åse-Linn og Bård Hoksrudås", "Bård Hoksrud", false},
	}
	for _, tc := range boundaryCases {
		if got := containsWholeName(tc.haystack, tc.needle); got != tc.want {
			t.Errorf("containsWholeName(%q, %q) = %v, want %v", tc.haystack, tc.needle, got, tc.want)
		}
	}
}

func TestPersonDossierStickyContextClearanceAndNorwegianInflections(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. viz.css .person-hero and .person-section clear .sticky-context on desktop and mobile (<=480px).
	wCSS := httptest.NewRecorder()
	h.ServeHTTP(wCSS, httptest.NewRequest(http.MethodGet, "/static/css/viz.css", nil))
	if wCSS.Code != http.StatusOK {
		t.Fatalf("GET /static/css/viz.css status = %d, want 200", wCSS.Code)
	}
	cssBody := wCSS.Body.String()
	for _, sel := range []string{`\.person-hero`, `\.person-section`} {
		desktopRe := regexp.MustCompile(`(?s)` + sel + `\s*\{[^}]*scroll-margin-top:\s*calc\(var\(--sp-9\)\s*\+\s*var\(--sp-6\)\)`)
		if !desktopRe.MatchString(cssBody) {
			t.Errorf("/static/css/viz.css: %s scroll-margin-top must use calc(var(--sp-9) + var(--sp-6)) on desktop", sel)
		}
	}
	mobileRe := regexp.MustCompile(`(?s)@media\s*\(max-width:\s*480px\)\s*\{[^}]*\.person-hero\s*,\s*\.person-section\s*\{[^}]*scroll-margin-top:\s*calc\(var\(--sp-9\)\s*\+\s*var\(--sp-8\)\)`)
	if !mobileRe.MatchString(cssBody) {
		t.Error("/static/css/viz.css: @media (max-width: 480px) must set .person-hero, .person-section scroll-margin-top to calc(var(--sp-9) + var(--sp-8))")
	}

	// 2. ISABUS (14 verv, 1 selskapsinteresse) renders singular "1 selskapsinteresse".
	isabusBody := html.UnescapeString(bodyOf(t, h, "/person/ISABUS"))
	if !strings.Contains(isabusBody, "14 verv · 1 selskapsinteresse") {
		t.Error("/person/ISABUS missing singular '14 verv · 1 selskapsinteresse'")
	}
	if strings.Contains(isabusBody, "1 selskapsinteresser") {
		t.Error("/person/ISABUS still renders '1 selskapsinteresser'")
	}

	// 3. ES renders clean Norwegian table without English source_note.
	esBody := html.UnescapeString(bodyOf(t, h, "/person/ES"))
	if strings.Contains(strings.ToLower(esBody), "register states") {
		t.Error("/person/ES leaked English 'register states' source_note")
	}
	if !strings.Contains(esBody, "2026-10-29") {
		t.Error("/person/ES missing start date 2026-10-29 in Fra column")
	}

	// 4. questionsExtraSummary helper and template render when QuestionsExtra has 1 item (16 total questions).
	if got := questionsExtraSummary(0); got != "" {
		t.Errorf("questionsExtraSummary(0) = %q, want empty", got)
	}
	if got := questionsExtraSummary(1); got != "Vis det siste skriftlige spørsmålet" {
		t.Errorf("questionsExtraSummary(1) = %q, want %q", got, "Vis det siste skriftlige spørsmålet")
	}
	if got := questionsExtraSummary(4); got != "Vis de øvrige 4 skriftlige spørsmålene" {
		t.Errorf("questionsExtraSummary(4) = %q, want %q", got, "Vis de øvrige 4 skriftlige spørsmålene")
	}

	bah, ok := data.PersonByID("BÅH")
	if !ok {
		t.Fatal("missing BÅH in dataset")
	}
	base := buildPersonDetailView(data.Store, bah, SnapshotDate)
	base.QuestionCount = 16
	base.QuestionsExtra = base.QuestionsExtra[:1]
	base.QuestionsExtraSummary = questionsExtraSummary(len(base.QuestionsExtra))
	personTmpl := template.Must(template.New("person.html.tmpl").Funcs(template.FuncMap{
		"year":               currentYear,
		"asset":              withVersion,
		"coreNav":            coreNavLinks,
		"isNavDropdownPath":  isNavDropdownPath,
		"exploreMenu":        exploreMenuGroups,
		"metaNav":            metaNavLinks,
		"evidenceClassBadge": evidenceClassBadge,
		"sourceTierShort":    sourceTierShort,
	}).ParseFS(web.Templates, "templates/person.html.tmpl", "templates/partials.tmpl"))
	var buf strings.Builder
	if err := personTmpl.ExecuteTemplate(&buf, "person.html.tmpl", base); err != nil {
		t.Fatalf("execute person.html.tmpl with 1 extra question: %v", err)
	}
	renderedExtra := html.UnescapeString(buf.String())
	if !strings.Contains(renderedExtra, "Vis det siste skriftlige spørsmålet (16 totalt)") {
		t.Errorf("1 extra question summary missing 'Vis det siste skriftlige spørsmålet (16 totalt)'")
	}
}

func TestPersonDossierMultiSessionProposals20262027DeviationsAndCrossRegisterMatches(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. Multi-session proposals (2026-2027 ahead of 2025-2026, plural "sesjonene", session column).
	rawOBT := bodyOf(t, h, "/person/OBT")
	obtBody := html.UnescapeString(rawOBT)
	if strings.Contains(obtBody, "Saker i sesjonen 2026-2027, 2025-2026") {
		t.Error("/person/OBT still uses singular 'Saker i sesjonen 2026-2027, 2025-2026'")
	}
	if !strings.Contains(obtBody, "Saker i sesjonene 2026-2027 og 2025-2026") {
		t.Error("/person/OBT missing pluralized 'Saker i sesjonene 2026-2027 og 2025-2026'")
	}
	obtProps := data.ProposalsForPerson("OBT")
	var first2627, first2526 string
	for _, pr := range obtProps {
		if pr.Session == "2026-2027" && first2627 == "" {
			first2627 = pr.Reference
		}
		if pr.Session == "2025-2026" && first2526 == "" {
			first2526 = pr.Reference
		}
	}
	if first2627 == "" || first2526 == "" {
		t.Fatalf("expected OBT to have proposals in both 2026-2027 (%q) and 2025-2026 (%q)", first2627, first2526)
	}
	propSecIdx := strings.Index(obtBody, `id="forslag-og-sporsmal"`)
	if propSecIdx < 0 {
		t.Fatal("/person/OBT missing #forslag-og-sporsmal")
	}
	propSec := obtBody[propSecIdx:]
	if !strings.Contains(propSec, "<th>Sesjon</th>") {
		t.Error("/person/OBT proposals table missing <th>Sesjon</th> column")
	}
	idx2627 := strings.Index(propSec, first2627)
	idx2526 := strings.Index(propSec, first2526)
	if idx2627 < 0 || idx2526 < 0 || idx2627 > idx2526 {
		t.Errorf("/person/OBT proposals not ordered 2026-2027 (%d) ahead of 2025-2026 (%d)", idx2627, idx2526)
	}

	// 2. Section 2: 2026-2027 deviations subsection for NA, HASABD, and ABIR (0 in 2026-2027 despite historical 14).
	naBody := html.UnescapeString(bodyOf(t, h, "/person/NA"))
	for _, want := range []string{
		"Registrerte avvik fra partilinjen i sesjonen 2026-2027",
		"Sak/?p=200350",
		"Stemte for",
		"Partilinje mot",
	} {
		if !strings.Contains(naBody, want) {
			t.Errorf("/person/NA missing 2026-2027 deviation item %q", want)
		}
	}

	hasBody := html.UnescapeString(bodyOf(t, h, "/person/HASABD"))
	for _, want := range []string{
		"Registrerte avvik fra partilinjen i sesjonen 2026-2027",
		"Sak/?p=200476",
		"Sak/?p=200468",
	} {
		if !strings.Contains(hasBody, want) {
			t.Errorf("/person/HASABD missing 2026-2027 deviation item %q", want)
		}
	}

	abirBody := html.UnescapeString(bodyOf(t, h, "/person/ABIR"))
	if !strings.Contains(abirBody, "Registrerte avvik fra partilinjen i sesjonen 2026-2027") {
		t.Error("/person/ABIR missing 2026-2027 deviations subsection")
	}
	if !strings.Contains(abirBody, "Ingen registrerte avvik fra eget partis linje i sesjonen 2026-2027") {
		t.Error("/person/ABIR missing clear empty note for 0 deviations in 2026-2027")
	}

	// 3. Section 1: Cross-register matches + InfluenceDisclaimer on NA, ABIR, BLA, HASABD.
	for _, tc := range []struct {
		id   string
		body string
		want []string
	}{
		{
			"NA", naBody,
			[]string{
				"Sammenfall mellom registrerte verv, høringer og partibidrag",
				"Pactum Sigma AS",
				"Pactum Theta AS",
				data.InfluenceDisclaimer,
			},
		},
		{
			"ABIR", abirBody,
			[]string{
				"Sammenfall mellom registrerte verv, høringer og partibidrag",
				"Redd Barna",
				"Samme komité som representanten sitter i",
				"Finanskomiteen",
				data.InfluenceDisclaimer,
			},
		},
		{
			"BLA", html.UnescapeString(bodyOf(t, h, "/person/BLA")),
			[]string{
				"Sammenfall mellom registrerte verv, høringer og partibidrag",
				"Nordland Fylkeskommune",
				"Samme komité som representanten sitter i",
				"Kommunal- og forvaltningskomiteen",
				data.InfluenceDisclaimer,
			},
		},
		{
			"HASABD", hasBody,
			[]string{
				"Sammenfall mellom registrerte verv, høringer og partibidrag",
				data.InfluenceDisclaimer,
			},
		},
	} {
		for _, w := range tc.want {
			if !strings.Contains(tc.body, w) {
				t.Errorf("/person/%s missing cross-register requirement %q", tc.id, w)
			}
		}
	}
}

func TestPersonDossierHistoricalDeviationAndHearingInflections(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, id := range []string{"ISABUS", "ANNREF"} {
		body := html.UnescapeString(bodyOf(t, h, "/person/"+id))
		if strings.Contains(body, "1 registrerte avvikene") {
			t.Errorf("/person/%s still renders ungrammatical '1 registrerte avvikene'", id)
		}
		if !strings.Contains(body, "(det ene registrerte avviket ovenfor gjelder en tidligere sesjon)") {
			t.Errorf("/person/%s missing singular historical deviation text '(det ene registrerte avviket ovenfor gjelder en tidligere sesjon)'", id)
		}
	}

	abirBody := html.UnescapeString(bodyOf(t, h, "/person/ABIR"))
	if !strings.Contains(abirBody, "(alle de 14 registrerte avvikene ovenfor gjelder tidligere sesjoner)") {
		t.Error("/person/ABIR missing plural historical deviation text '(alle de 14 registrerte avvikene ovenfor gjelder tidligere sesjoner)'")
	}

	for _, id := range []string{"HEA", "FES"} {
		body := html.UnescapeString(bodyOf(t, h, "/person/"+id))
		for _, bad := range []string{"1 høringer", "1 muntlige innlegg", "1 skriftlige innspill"} {
			if regexp.MustCompile(`(?:^|[^0-9])` + regexp.QuoteMeta(bad)).MatchString(body) {
				t.Errorf("/person/%s still renders ungrammatical %q", id, bad)
			}
		}
		matches := data.PersonCrossRegisterMatches(id)
		foundHearing := false
		for _, m := range matches {
			if !m.MatchedHearing {
				continue
			}
			foundHearing = true
			want := fmt.Sprintf("%s (%s, %s)",
				pluralNO(m.HearingCount, "høring", "høringer"),
				pluralNO(m.OralCount, "muntlig innlegg", "muntlige innlegg"),
				pluralNO(m.WrittenCount, "skriftlig innspill", "skriftlige innspill"),
			)
			if !strings.Contains(body, want) {
				t.Errorf("/person/%s missing grammatical hearing summary %q", id, want)
			}
		}
		if !foundHearing {
			t.Fatalf("expected /person/%s to have at least one MatchedHearing entry", id)
		}
	}
}

func TestPersonCrossRegisterMatchesPrecomputedOrderAndConcurrencySafety(t *testing.T) {
	if got := personCrossMatches(""); got != nil {
		t.Errorf("personCrossMatches(empty) = %v, want nil", got)
	}
	if got := personCrossMatches("UKJENT99"); got != nil {
		t.Errorf("personCrossMatches(UKJENT99) = %v, want nil", got)
	}

	// Verify exact parity (both content and deterministic order) across all 169 MPs
	// against AllPersonCrossRegisterMatches, plus direct PersonCrossRegisterMatches spot-checks.
	byPerson := map[string][]data.PersonRegisterMatch{}
	for _, m := range data.AllPersonCrossRegisterMatches() {
		byPerson[m.PersonID] = append(byPerson[m.PersonID], m)
	}
	for _, p := range data.People() {
		got := personCrossMatches(p.ID)
		want := byPerson[p.ID]
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("personCrossMatches(%s) diverged from AllPersonCrossRegisterMatches:\n got: %+v\nwant: %+v", p.ID, got, want)
		}
	}
	for _, id := range []string{"NA", "ABIR", "BLA", "HEA", "FES", "ISABUS", "HASABD"} {
		got := personCrossMatches(id)
		want := data.PersonCrossRegisterMatches(id)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("personCrossMatches(%s) diverged from data.PersonCrossRegisterMatches:\n got: %+v\nwant: %+v", id, got, want)
		}
	}

	// Verify returned slice is a defensive copy: mutating it must not affect future lookups.
	orig := personCrossMatches("NA")
	if len(orig) == 0 {
		t.Fatal("expected NA to have cross-register matches")
	}
	firstOrg := orig[0].OrgName
	orig[0].OrgName = "MUTATED"
	again := personCrossMatches("NA")
	if again[0].OrgName != firstOrg {
		t.Fatalf("personCrossMatches mutated cached slice: got %q, want %q", again[0].OrgName, firstOrg)
	}

	// Verify concurrent requests to /person/{id} under -race return deterministic results.
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	ids := []string{"NA", "ABIR", "BLA", "HEA", "ISABUS"}
	baseline := make(map[string]string, len(ids))
	for _, id := range ids {
		baseline[id] = bodyOf(t, h, "/person/"+id)
	}
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, id := range ids {
				if got := bodyOf(t, h, "/person/"+id); got != baseline[id] {
					t.Errorf("concurrent /person/%s diverged from baseline", id)
				}
			}
		}()
	}
	wg.Wait()
}
