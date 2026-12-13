package server

import (
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// TestSitemapCoversEveryNavPage ties the sitemap to the navigation. The
// hardcoded list it replaced had silently lost eight pages, so a page could be
// reachable by link and still invisible to a crawler.
func TestSitemapCoversEveryNavPage(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	body := w.Body.String()

	for _, l := range navLinks {
		if l.Href == "/resultat" {
			continue
		}
		if !strings.Contains(body, "<loc>"+siteBase+l.Href+"</loc>") {
			t.Errorf("sitemap is missing %s", l.Href)
		}
	}
	for _, p := range []string{"/personvern", "/personer", "/na"} {
		if !strings.Contains(body, "<loc>"+siteBase+p+"</loc>") {
			t.Errorf("sitemap is missing %s", p)
		}
	}
	if strings.Contains(body, "/programmer") {
		t.Error("sitemap still lists retired route /programmer")
	}
	if strings.Contains(body, "/resultat") {
		t.Error("sitemap lists /resultat, which renders empty to a crawler")
	}
}

func TestSitemapEveryURLReturns200(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("/sitemap.xml returned %d, want 200", w.Code)
	}

	var sm struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(w.Body.Bytes(), &sm); err != nil {
		t.Fatalf("unmarshal /sitemap.xml: %v", err)
	}
	if len(sm.URLs) == 0 {
		t.Fatal("sitemap returned 0 URLs")
	}
	for _, u := range sm.URLs {
		if !strings.HasPrefix(u.Loc, siteBase) {
			t.Errorf("unexpected <loc> %q without siteBase %q", u.Loc, siteBase)
			continue
		}
		path := strings.TrimPrefix(u.Loc, siteBase)
		if path == "" {
			path = "/"
		}
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest("GET", path, nil))
		if rw.Code != http.StatusOK {
			t.Errorf("sitemap URL %s returned status %d, want 200", path, rw.Code)
		}
	}
	t.Logf("verified %d sitemap URLs return HTTP 200", len(sm.URLs))
}

func TestSitemapIncludesAll169PersonDossiers(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("/sitemap.xml returned %d, want 200", w.Code)
	}
	body := w.Body.String()
	ppl := data.People()
	if len(ppl) != 169 {
		t.Fatalf("len(data.People()) = %d, want 169", len(ppl))
	}
	for _, p := range ppl {
		want := "<loc>" + siteBase + "/person/" + url.PathEscape(p.ID) + "</loc>"
		if !strings.Contains(body, want) {
			t.Errorf("sitemap missing person URL %s", want)
		}
	}
	if !strings.Contains(body, "<loc>"+siteBase+"/person/B%C3%85H</loc>") {
		t.Error("sitemap missing escaped UTF-8 URL for BÅH")
	}
}

func TestRetiredURLsRedirect301(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	cases := []struct {
		from string
		to   string
	}{
		{"/programmer", "/partier"},
		{"/utsagn/43", "/utsagn/7"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.from, nil))
		if w.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s returned status %d, want 301", tc.from, w.Code)
		}
		if got := w.Header().Get("Location"); got != tc.to {
			t.Errorf("GET %s Location = %q, want %q", tc.from, got, tc.to)
		}
	}
}
