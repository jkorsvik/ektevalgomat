package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// The site had no page-level identity: all thirteen pages carried
// <h1 class="site-title">Ekte valgomat</h1>, so the first-level heading named the site
// on every page and no page named itself. /rommet then added its own h1 and had two.
// These guards keep the structure fixed.
//
// readerPages is every page a reader is meant to reach from the navigation,
// derived directly from navLinks so a newly added page (such as /personer)
// cannot drift outside the consistency guards. Utility and detail pages are
// deliberately absent: they are reached from a statement or a party, not from
// the menu.
func readerPages() []string {
	seen := make(map[string]bool, len(navLinks))
	pages := make([]string, 0, len(navLinks))
	for _, l := range navLinks {
		if l.Href == "" || seen[l.Href] {
			continue
		}
		seen[l.Href] = true
		pages = append(pages, l.Href)
	}
	return pages
}

func newTestServer() http.Handler {
	return New(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func bodyOf(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != 200 {
		t.Fatalf("%s: status %d", path, w.Code)
	}
	return w.Body.String()
}

// TestEveryPageHasExactlyOneHeadingOfItsOwn: one h1, and it is not the site name.
func TestEveryPageHasExactlyOneHeadingOfItsOwn(t *testing.T) {
	h := newTestServer()
	pages := append(readerPages(), "/personvern", "/utsagn/1", "/parti/ap")
	checked := 0
	for _, path := range pages {
		body := bodyOf(t, h, path)
		n := strings.Count(body, "<h1")
		if n != 1 {
			t.Errorf("%s: %d <h1> elements, want exactly 1", path, n)
			continue
		}
		checked++
		if strings.Contains(body, `<h1 class="site-title"`) {
			t.Errorf("%s: the site name is the h1; the page must name itself", path)
		}
		if !strings.Contains(body, `<p class="site-title">`) {
			t.Errorf("%s: the brand is not rendered as a paragraph link", path)
		}
		// The heading must be a real page name, not an empty element.
		m := regexp.MustCompile(`<h1[^>]*>([^<]*)</h1>`).FindStringSubmatch(body)
		if m == nil || len(strings.TrimSpace(m[1])) < 3 {
			t.Errorf("%s: the h1 is empty", path)
		}
	}
	if checked < 19 {
		t.Fatalf("only %d pages checked: this guard walked nothing", checked)
	}
	t.Logf("%d pages, each with one h1 of its own", checked)
}

// TestEveryPageHasUnifiedSiteFooterAndSkipLink enforces cross-site a11y landmarks,
// dark-mode theme-color metadata, and single aria-current="page" semantics.
func TestEveryPageHasUnifiedSiteFooterAndSkipLink(t *testing.T) {
	h := newTestServer()
	navSet := map[string]bool{}
	for _, p := range readerPages() {
		navSet[p] = true
	}
	pages := append(readerPages(), "/personvern", "/utsagn/1", "/parti/ap")
	mainIDRe := regexp.MustCompile(`<main\b[^>]*\bid="main-content"`)
	for _, path := range pages {
		body := bodyOf(t, h, path)
		if !strings.Contains(body, `<footer class="site">`) || !strings.Contains(body, `</footer>`) {
			t.Errorf("%s: missing unified <footer class=\"site\"> landmark", path)
		}
		if !strings.Contains(body, `class="footer-links"`) {
			t.Errorf("%s: footer missing footer-links navigation", path)
		}
		if !strings.Contains(body, `<a class="skip-link" href="#main-content">`) {
			t.Errorf("%s: missing skip-to-main link", path)
		}
		if !mainIDRe.MatchString(body) {
			t.Errorf("%s: <main> is missing id=\"main-content\"", path)
		}
		if !strings.Contains(body, `<meta name="theme-color" media="(prefers-color-scheme: light)"`) {
			t.Errorf("%s: missing light-mode theme-color meta tag", path)
		}
		if !strings.Contains(body, `<meta name="theme-color" media="(prefers-color-scheme: dark)"`) {
			t.Errorf("%s: missing dark-mode theme-color meta tag", path)
		}
		if strings.Contains(body, `<summary aria-current="page">`) {
			t.Errorf("%s: <summary> must not carry aria-current=\"page\" (use class=\"is-current\")", path)
		}
		cur := strings.Count(body, `aria-current="page"`)
		if navSet[path] {
			if cur != 1 {
				t.Errorf("%s: has %d aria-current=\"page\" attributes, want exactly 1", path, cur)
			}
		} else if cur > 1 {
			t.Errorf("%s: has %d aria-current=\"page\" attributes, want at most 1", path, cur)
		}
	}
}

// TestPartierTemaHighlightsOnlySelectedPill guards against highlighting both
// "Alle temaer" and the selected theme pill on /partier?tema=...
func TestPartierTemaHighlightsOnlySelectedPill(t *testing.T) {
	h := newTestServer()
	activeRe := regexp.MustCompile(`<a class="program-nav-link is-active" href="([^"]+)"`)

	focused := bodyOf(t, h, "/partier?tema=barns-muligheter")
	matches := activeRe.FindAllStringSubmatch(focused, -1)
	if len(matches) != 1 {
		t.Fatalf("/partier?tema=barns-muligheter: got %d active pills (%v), want exactly 1", len(matches), matches)
	}
	if matches[0][1] != "/partier?tema=barns-muligheter" {
		t.Errorf("/partier?tema=barns-muligheter: active pill href = %q, want %q", matches[0][1], "/partier?tema=barns-muligheter")
	}

	unfocused := bodyOf(t, h, "/partier")
	allMatches := activeRe.FindAllStringSubmatch(unfocused, -1)
	if len(allMatches) != 1 {
		t.Fatalf("/partier: got %d active pills (%v), want exactly 1", len(allMatches), allMatches)
	}
	if allMatches[0][1] != "/partier" {
		t.Errorf("/partier: active pill href = %q, want %q", allMatches[0][1], "/partier")
	}
}

// TestTheNavReachesEveryReaderPage: a page that exists but is not in the navigation is
// a page nobody finds. Before this, eight pages were linked only from a footer line.
func TestTheNavReachesEveryReaderPage(t *testing.T) {
	h := newTestServer()
	// The nav is rendered from navLinks, so check the definition against the routes a
	// reader is meant to reach, and then check it actually reaches the HTML.
	inNav := map[string]bool{}
	for _, l := range navLinks {
		inNav[l.Href] = true
	}
	for _, path := range readerPages() {
		if !inNav[path] {
			t.Errorf("%s is a reader page but not in navLinks", path)
		}
	}
	body := bodyOf(t, h, "/kart")
	m := regexp.MustCompile(`(?s)<nav[^>]*>(.*?)</nav>`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no <nav> in the header")
	}
	reached := 0
	for _, path := range readerPages() {
		if strings.Contains(m[1], `href="`+path+`"`) {
			reached++
		}
	}
	if reached != len(readerPages()) {
		t.Errorf("the nav reaches %d of %d reader pages", reached, len(readerPages()))
	}
	// And it marks where the reader is, or it is only a list of links.
	if !strings.Contains(body, `aria-current="page"`) {
		t.Error("the nav does not mark the current page")
	}
	if !strings.Contains(body, `<a href="/kart" aria-current="page">`) {
		t.Error("the current page is not the one marked")
	}
	t.Logf("nav reaches all %d reader pages and marks the current one", reached)
}

// TestReaderPagesCoversEveryNavLink: readerPages must not drift behind navLinks.
// A hand-maintained slice missed /personer, leaving it outside the heading and
// dot-decimal consistency guards.
func TestReaderPagesCoversEveryNavLink(t *testing.T) {
	pages := readerPages()
	seen := make(map[string]bool, len(pages))
	for _, p := range pages {
		if seen[p] {
			t.Errorf("readerPages() contains duplicate path %q", p)
		}
		seen[p] = true
	}
	for _, l := range navLinks {
		if !seen[l.Href] {
			t.Errorf("navLink %q (%s) is missing from readerPages()", l.Href, l.Label)
		}
	}
	if !seen["/personer"] {
		t.Error("/personer must be covered by readerPages()")
	}
}

// TestNoPagePrintsADotDecimal: Norwegian text uses a comma. /kart shipped 108 cells
// reading "-0.2" while every other figure on the site read "-0,2", which a reader
// reads as two different scales.
func TestNoPagePrintsADotDecimal(t *testing.T) {
	h := newTestServer()
	dot := regexp.MustCompile(`>[-−]?[0-9]+\.[0-9]+<`)
	pages := append(readerPages(), "/personvern", "/utsagn/52")
	scanned, cells := 0, 0
	for _, path := range pages {
		body := bodyOf(t, h, path)
		scanned++
		if found := dot.FindAllString(body, -1); len(found) > 0 {
			cells += len(found)
			t.Errorf("%s: %d cells print a dot decimal, e.g. %q", path, len(found), found[0])
		}
	}
	if scanned < 15 {
		t.Fatalf("only %d pages scanned: this guard proved nothing", scanned)
	}
	t.Logf("%d pages scanned, %d dot decimals", scanned, cells)
}
