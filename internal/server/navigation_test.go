package server

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func TestNavigationGroupsAreExplicitAndMarkExploreCurrent(t *testing.T) {
	if got := len(coreNavLinks()); got != 6 {
		t.Errorf("core navigation has %d links, want 6", got)
	}
	// The hub plus eleven deeper analytical pages remain inside Utforsk;
	// /sagt-og-stemt, /folg-pengene, and /sammenlign are promoted to core nav
	// while still linked from the /utforsk hub.
	if got := len(exploreNavLinks()); got != 12 {
		t.Errorf("explore navigation has %d links, want 12", got)
	}
	if got := len(metaNavLinks()); got != 4 {
		t.Errorf("meta navigation has %d links, want 4", got)
	}
	if got := len(navLinks); got != 22 {
		t.Errorf("total navigation links = %d, want 22", got)
	}
	for _, link := range navLinks {
		switch link.Group {
		case "core", "explore", "meta":
		default:
			t.Errorf("%s has no valid navigation group", link.Href)
		}
	}

	srv := newTestServer()
	body := bodyOf(t, srv, "/rommet")
	navRe := regexp.MustCompile(`(?s)<nav aria-label="Hovedmeny">(.*?)</nav>`)
	navMatch := navRe.FindStringSubmatch(body)
	if navMatch == nil {
		t.Fatal("missing primary <nav aria-label=\"Hovedmeny\">")
	}
	navHTML := navMatch[1]

	detailsIdx := strings.Index(navHTML, `<details class="nav-explore">`)
	if detailsIdx < 0 {
		t.Fatal("primary <nav> missing <details class=\"nav-explore\">")
	}
	topLevelHTML := navHTML[:detailsIdx]
	dropdownHTML := navHTML[detailsIdx:]

	// Flagship civic tools must sit directly in top-level <nav>, not buried
	// only inside <details class="nav-explore">.
	flagships := []string{"/", "/sagt-og-stemt", "/folg-pengene", "/sammenlign", "/partier", "/resultat"}
	for _, href := range flagships {
		needle := `href="` + href + `"`
		if !strings.Contains(topLevelHTML, needle) {
			t.Errorf("flagship route %s is not directly in top-level <nav>", href)
		}
		if strings.Contains(dropdownHTML, needle) {
			t.Errorf("flagship route %s is duplicated inside <details class=\"nav-explore\">", href)
		}
	}

	// All 22 reader routes must remain reachable inside <nav>.
	for _, path := range readerPages() {
		if !strings.Contains(navHTML, `href="`+path+`"`) {
			t.Errorf("route %s is missing from <nav>", path)
		}
	}

	// Explore route marks Utforsk with class="is-current" and carries one aria-current.
	if !strings.Contains(body, `<summary class="is-current">Utforsk</summary>`) {
		t.Error("the collapsed Utforsk menu does not mark its own section with class=\"is-current\"")
	}
	if strings.Contains(body, `<summary aria-current="page">`) {
		t.Error("the Utforsk <summary> must not duplicate aria-current=\"page\"")
	}
	if !strings.Contains(body, `<a href="/rommet" aria-current="page">`) {
		t.Error("the active explore link /rommet does not carry aria-current=\"page\"")
	}
	if got := strings.Count(body, `aria-current="page"`); got != 1 {
		t.Errorf("/rommet has %d aria-current=\"page\" attributes, want exactly 1", got)
	}

	// Flagship routes mark their own top-level link, not Utforsk.
	for _, path := range []string{"/sagt-og-stemt", "/folg-pengene", "/sammenlign"} {
		pb := bodyOf(t, srv, path)
		if !strings.Contains(pb, `<a href="`+path+`" aria-current="page">`) {
			t.Errorf("%s: top-level nav link missing aria-current=\"page\"", path)
		}
		if strings.Contains(pb, `<summary class="is-current">Utforsk</summary>`) {
			t.Errorf("%s: flagship route should not mark Utforsk dropdown as is-current", path)
		}
		if got := strings.Count(pb, `aria-current="page"`); got != 1 {
			t.Errorf("%s has %d aria-current=\"page\" attributes, want exactly 1", path, got)
		}
	}

	// The /utforsk hub must link the flagship tools and the meeting explorer.
	hubBody := bodyOf(t, srv, "/utforsk")
	mainIdx := strings.Index(hubBody, `<main id="main-content"`)
	if mainIdx < 0 {
		t.Fatal("/utforsk missing <main id=\"main-content\"")
	}
	hubMain := hubBody[mainIdx:]
	for _, href := range []string{"/sagt-og-stemt", "/folg-pengene", "/sammenlign", "/lobby"} {
		if !strings.Contains(hubMain, `href="`+href+`"`) {
			t.Errorf("/utforsk hub main content missing link %s", href)
		}
	}
}

func TestPlainNorwegianCopyAndCleanFrontHero(t *testing.T) {
	srv := newTestServer()

	// /sagt-og-stemt must use plain everyday Norwegian in its contract and intros,
	// without insider jargon like "kildegrad A-handlinger" or "(kildegrad A)".
	ssBody := bodyOf(t, srv, "/sagt-og-stemt")
	for _, jargon := range []string{"kildegrad A-handlinger", "kildegrad A"} {
		if strings.Contains(ssBody, jargon) {
			t.Errorf("/sagt-og-stemt still contains wonk jargon %q in public copy", jargon)
		}
	}
	if !strings.Contains(ssBody, "offisielle stortingsvedtak og voteringer") {
		t.Error("/sagt-og-stemt missing plain-Norwegian phrase \"offisielle stortingsvedtak og voteringer\"")
	}

	// /sammenlign must not render redundant double year "(2026–2027) (2027)".
	cmpBody := bodyOf(t, srv, "/sammenlign")
	if strings.Contains(cmpBody, "(2026–2027) (2027)") {
		t.Error("/sammenlign still renders redundant double year \"(2026–2027) (2027)\"")
	}
	if !strings.Contains(cmpBody, "statsbudsjettet for 2027 (Innst. 2 S)") {
		t.Error("/sammenlign missing plain-Norwegian source phrasing \"statsbudsjettet for 2027 (Innst. 2 S)\"")
	}

	// Front-page hero must stay punchy: the uncomparable-statement caveat belongs
	// below the quiz/overview area, never inside <section class="card front-intro">.
	if len(uncomparableStatements(data.Store)) > 0 {
		frontBody := bodyOf(t, srv, "/")
		heroRe := regexp.MustCompile(`(?s)<section class="card front-intro">(.*?)</section>`)
		heroMatch := heroRe.FindStringSubmatch(frontBody)
		if heroMatch == nil {
			t.Fatal("/ missing <section class=\"card front-intro\">")
		}
		if strings.Contains(heroMatch[1], "front-caveat") || strings.Contains(heroMatch[1], "teller ikke ennå") {
			t.Error("/ hero card (.front-intro) still contains defensive caveat; move it below the quiz/overview area")
		}
		quizIdx := strings.Index(frontBody, `id="quiz-frame"`)
		caveatIdx := strings.Index(frontBody, "front-caveat")
		if quizIdx < 0 || caveatIdx < 0 || caveatIdx < quizIdx {
			t.Errorf("/ .front-caveat (idx %d) must appear after #quiz-frame (idx %d)", caveatIdx, quizIdx)
		}
	}
}
