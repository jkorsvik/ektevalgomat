package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func TestStatementPerspectivesRenderedOnTransparencyStatements(t *testing.T) {
	h := newTestServer()

	dotCellRe := regexp.MustCompile(`>[-−]?[0-9]+\.[0-9]+<`)
	dotProseRe := regexp.MustCompile(`\b[0-9]+\.[0-9]+\b`)
	inlineStyleRe := regexp.MustCompile(`(?i)\bstyle\s*=`)
	inlineScriptRe := regexp.MustCompile(`(?i)<script\b[^>]*>[^<]*[^\s<]`)
	idAttrRe := regexp.MustCompile(`\bid="([^"]+)"`)
	hashHrefRe := regexp.MustCompile(`href="#([^"]+)"`)

	for num := 1; num <= 5; num++ {
		id := fmt.Sprintf("utsagn-0%d", num)
		stmt, ok := data.Store.Statement(id)
		if !ok {
			t.Fatalf("statement %s missing from Store", id)
		}
		if stmt.Perspectives == nil {
			t.Errorf("%s: Perspectives is nil, want balanced perspectives", id)
			continue
		}
		if strings.TrimSpace(stmt.Perspectives.For) == "" {
			t.Errorf("%s: Perspectives.For is empty", id)
		}
		if strings.TrimSpace(stmt.Perspectives.Mot) == "" {
			t.Errorf("%s: Perspectives.Mot is empty", id)
		}
		if strings.TrimSpace(stmt.Perspectives.SourceNote) == "" {
			t.Errorf("%s: Perspectives.SourceNote is empty", id)
		}

		// Guard against dot decimals in the Norwegian perspectives prose itself.
		for field, val := range map[string]string{
			"for":         stmt.Perspectives.For,
			"mot":         stmt.Perspectives.Mot,
			"source_note": stmt.Perspectives.SourceNote,
		} {
			if m := dotProseRe.FindString(val); m != "" {
				t.Errorf("%s perspectives.%s contains dot decimal %q (use Norwegian comma)", id, field, m)
			}
		}

		path := fmt.Sprintf("/utsagn/%d", num)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, want 200", path, w.Code)
		}
		body := w.Body.String()

		for _, want := range []string{
			"Hovedargumenter fra stortingsbehandlingen",
			"Argumenter for påstanden",
			"Argumenter mot påstanden",
			"Grunnlag:",
			stmt.Perspectives.SourceNote,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q in rendered HTML", path, want)
			}
		}

		if found := dotCellRe.FindAllString(body, -1); len(found) > 0 {
			t.Errorf("%s: found dot decimal cells %v", path, found)
		}
		if inlineStyleRe.MatchString(body) {
			t.Errorf("%s: contains forbidden inline style= attribute", path)
		}
		if inlineScriptRe.MatchString(body) {
			t.Errorf("%s: contains forbidden inline <script> block", path)
		}

		// Every intra-page #fragment link must target a real id= on the same page.
		ids := make(map[string]bool)
		for _, m := range idAttrRe.FindAllStringSubmatch(body, -1) {
			ids[m[1]] = true
		}
		for _, m := range hashHrefRe.FindAllStringSubmatch(body, -1) {
			frag := m[1]
			if !ids[frag] {
				t.Errorf("%s: broken intra-page fragment href=\"#%s\"", path, frag)
			}
		}
	}

	// A statement without Perspectives (e.g. utsagn-06) must not render an empty card.
	body6 := bodyOf(t, h, "/utsagn/6")
	if strings.Contains(body6, "perspectives-card") || strings.Contains(body6, "Argumenter for påstanden") {
		t.Error("/utsagn/6 has nil Perspectives but rendered the perspectives card")
	}
}
