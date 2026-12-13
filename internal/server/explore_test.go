package server

import (
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// These tests cover the shared contract, the hub and the related-question links.

func TestPageSetCoversEveryExploreMenuPage(t *testing.T) {
	inPages := map[string]bool{}
	for _, s := range explorePages {
		if inPages[s.Href] {
			t.Errorf("%s appears twice in the page set", s.Href)
		}
		inPages[s.Href] = true
	}
	for _, link := range navLinks {
		if link.Group != "explore" || link.Href == "/utforsk" {
			continue
		}
		if !inPages[link.Href] {
			t.Errorf("%s is in the Utforsk menu but not in the page set", link.Href)
		}
	}
	if len(inPages) != len(explorePages) {
		t.Fatalf("%d entries but %d distinct hrefs", len(explorePages), len(inPages))
	}
}

// A step with an empty contract line would render a heading over nothing.
func TestEveryStepStatesQuestionSourceAndGap(t *testing.T) {
	for _, s := range explorePages {
		info := exploreInfo(s.Href)
		if strings.TrimSpace(info.Question) == "" {
			t.Errorf("%s has no question", s.Href)
		}
		if strings.TrimSpace(info.Source) == "" {
			t.Errorf("%s has no source line", s.Href)
		}
		if strings.TrimSpace(info.Missing) == "" {
			t.Errorf("%s says nothing about what it cannot show", s.Href)
		}
	}
}

// Every page offers at least two related questions in its own reader group.
// There is no prescribed next chapter and no last page that becomes a dead end.
func TestEveryExplorePageHasRelatedQuestions(t *testing.T) {
	for _, s := range explorePages {
		info := exploreInfo(s.Href)
		if len(info.Related) < 2 {
			t.Errorf("%s has %d related pages, want at least 2", s.Href, len(info.Related))
		}
		for _, related := range info.Related {
			if related.Href == s.Href {
				t.Errorf("%s points to itself", s.Href)
			}
			if exploreInfo(related.Href).Href == "" {
				t.Errorf("%s points at unknown related page %s", s.Href, related.Href)
			}
		}
	}
}

// The pages must show the contract and the way back to the hub. A contract
// defined in Go and never rendered is a comment, not a mechanism.
func TestEveryExplorePageRendersItsContractAndRelatedQuestions(t *testing.T) {
	srv := newTestServer()
	for _, s := range explorePages {
		body := bodyOf(t, srv, s.Href)
		if !strings.Contains(body, "Spørsmålet:") {
			t.Errorf("%s does not state its question", s.Href)
		}
		if !strings.Contains(body, "Det som mangler:") {
			t.Errorf("%s does not state what it cannot show", s.Href)
		}
		if !strings.Contains(body, `href="/utforsk"`) || !strings.Contains(body, "Alle spørsmål") {
			t.Errorf("%s does not link back to the question hub", s.Href)
		}
		if !strings.Contains(body, "Relaterte spørsmål:") {
			t.Errorf("%s has no related-question navigation", s.Href)
		}
		for _, related := range exploreInfo(s.Href).Related {
			if !strings.Contains(body, `href="`+related.Href+`"`) {
				t.Errorf("%s does not link to related page %s", s.Href, related.Href)
			}
		}
	}
}

// quoteCounts returns (total, withQuote) and the source line uses both. Swapping
// them shipped "730 av 730 har et ordrett sitat" next to "406 mangler sitat" on
// the same page. This ties each number to the function that produces it.
func TestContractQuoteNumbersMatchTheData(t *testing.T) {
	total, withQuote := quoteCounts(data.Store)
	src := exploreSource("/kart")
	gap := exploreGap("/kart")
	if !strings.Contains(src, thousands(total)+" påstander") {
		t.Errorf("source line does not state %d påstander: %s", total, src)
	}
	if !strings.Contains(src, thousands(withQuote)+" av dem har et ordrett sitat") {
		t.Errorf("source line does not state %d with a quote: %s", withQuote, src)
	}
	if total == withQuote {
		t.Fatal("the fixture has as many quotes as rows; this test cannot tell the two numbers apart")
	}
	if !strings.Contains(gap, thousands(total-withQuote)+" påstander har ingen lagret sitat") {
		t.Errorf("gap line does not state %d without a quote: %s", total-withQuote, gap)
	}
}

func TestExploreCacheAndPrecomputedRoutesAreConcurrencySafe(t *testing.T) {
	srv := newTestServer()
	routes := []string{
		"/sagt-og-stemt",
		"/folg-pengene",
		"/stemmer",
		"/kart",
		"/makt",
		"/penger",
		"/eierskap",
		"/tidslinje",
		"/data/utsagn.json",
		"/data/evidens.csv",
	}

	baseline := make(map[string]string, len(routes))
	for _, route := range routes {
		baseline[route] = bodyOf(t, srv, route)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, s := range explorePages {
				info := exploreInfo(s.Href)
				if info.Href != s.Href || len(info.Related) < 2 {
					t.Errorf("exploreInfo(%s) returned invalid step: %+v", s.Href, info)
				}
			}
			if groups := exploreMenuGroups(); len(groups) != 3 {
				t.Errorf("exploreMenuGroups() len = %d, want 3", len(groups))
			}
			for _, route := range routes {
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
				if w.Code != 200 {
					t.Errorf("%s: status %d", route, w.Code)
					continue
				}
				if w.Body.String() != baseline[route] {
					t.Errorf("%s: concurrent response diverged from baseline", route)
				}
			}
		}()
	}
	wg.Wait()
}

func TestPengerContractStatesBothSourcesAndRemainingGap(t *testing.T) {
	src := exploreSource("/penger")
	gap := exploreGap("/penger")

	for _, want := range []string{"SSB tabell 11233", "Partiloven", "sentralleddet"} {
		if !strings.Contains(src, want) {
			t.Errorf("exploreSource(/penger) missing %q: %q", want, src)
		}
	}
	if strings.Contains(gap, "ikke hvem som ga det") {
		t.Errorf("exploreGap(/penger) still contains stale claim: %q", gap)
	}
	for _, want := range []string{"2024–2025", "sentralledd", "terskel", "lokallag", "ungdomspartier"} {
		if !strings.Contains(gap, want) {
			t.Errorf("exploreGap(/penger) missing %q: %q", want, gap)
		}
	}
}

func TestExploreGapDerivesHTTP500CountAndFormatsInflections(t *testing.T) {
	srcBytes, err := os.ReadFile("explore.go")
	if err != nil {
		t.Fatalf("read explore.go: %v", err)
	}
	if strings.Contains(string(srcBytes), "106 komitéhøringer") {
		t.Error("explore.go still hardcodes '106 komitéhøringer'; derive dynamically from data.HearingsSummary().HearingsHTTP500NoData")
	}

	hs := data.HearingsSummary()
	want500 := pluralNO(hs.HearingsHTTP500NoData, "komitéhøring", "komitéhøringer")
	for _, route := range []string{"/na", "/makt"} {
		if got := exploreGap(route); !strings.Contains(got, want500) {
			t.Errorf("exploreGap(%q) = %q, missing dynamic %q", route, got, want500)
		}
	}

	naSrc := exploreSource("/na")
	for _, want := range []string{
		pluralNO(len(data.ProposalsForSession("2026-2027")), "nytt forslag", "nye forslag"),
		pluralNO(data.QuestionsSummary().Counts.Questions, "skriftlig spørsmål", "skriftlige spørsmål"),
		pluralNO(len(data.AuditReports()), "kontrollrapport", "kontrollrapporter"),
	} {
		if !strings.Contains(naSrc, want) {
			t.Errorf("exploreSource(/na) = %q, missing %q", naSrc, want)
		}
	}

	if got := formatExploreMaktGap(1); !strings.Contains(got, "1 komitéhøring ") || strings.Contains(got, "1 komitéhøringer") {
		t.Errorf("formatExploreMaktGap(1) = %q, want singular '1 komitéhøring'", got)
	}
	if got := formatExploreNaGap(SnapshotDate, 1); !strings.Contains(got, "1 komitéhøring ") || strings.Contains(got, "1 komitéhøringer") {
		t.Errorf("formatExploreNaGap(..., 1) = %q, want singular '1 komitéhøring'", got)
	}
	if got := formatExploreNaSource(1, 1, 1); !strings.Contains(got, "1 nytt forslag, 1 skriftlig spørsmål, 1 kontrollrapport") {
		t.Errorf("formatExploreNaSource(1, 1, 1) = %q", got)
	}
	if got := formatExploreNaSource(0, 0, 0); !strings.Contains(got, "0 nye forslag, 0 skriftlige spørsmål, 0 kontrollrapporter") {
		t.Errorf("formatExploreNaSource(0, 0, 0) = %q", got)
	}
}
