package server

import (
	"strings"
	"testing"
)

func TestNavigationGroupsAreExplicitAndMarkExploreCurrent(t *testing.T) {
	if got := len(coreNavLinks()); got != 3 {
		t.Errorf("core navigation has %d links, want 3", got)
	}
	// The hub plus twelve explore/guide pages (including /sammenlign,
	// /sagt-og-stemt, and /folg-pengene). The hub is the reader-facing entry;
	// all explore pages stay directly reachable from the grouped menu.
	if got := len(exploreNavLinks()); got != 13 {
		t.Errorf("explore navigation has %d links, want 13", got)
	}
	if got := len(metaNavLinks()); got != 4 {
		t.Errorf("meta navigation has %d links, want 4", got)
	}
	for _, link := range navLinks {
		switch link.Group {
		case "core", "explore", "meta":
		default:
			t.Errorf("%s has no valid navigation group", link.Href)
		}
	}
	body := bodyOf(t, newTestServer(), "/rommet")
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
}
