package server

import (
	"encoding/xml"
	"html"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

type testSitemapURLSet struct {
	URLs []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
}

// TestInternalFragmentsResolve crawls all pages from /sitemap.xml plus
// /resultat and sample parameterized pages, verifies every internal #fragment
// link points to a real id="<frag>" in the target HTML, and checks that
// /bidra links /metode#kildehierarki to a real id="kildehierarki" on /metode.
func TestInternalFragmentsResolve(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	cache := map[string]string{}
	fetch := func(target string) string {
		t.Helper()
		if body, ok := cache[target]; ok {
			return body
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		if w.Code != 200 {
			t.Fatalf("GET %s returned status %d, want 200", target, w.Code)
		}
		body := w.Body.String()
		cache[target] = body
		return body
	}

	smXML := fetch("/sitemap.xml")
	var sm testSitemapURLSet
	if err := xml.Unmarshal([]byte(smXML), &sm); err != nil {
		t.Fatalf("unmarshal /sitemap.xml: %v", err)
	}
	if len(sm.URLs) == 0 {
		t.Fatal("/sitemap.xml returned 0 URLs")
	}

	var pages []string
	seenPage := map[string]bool{}
	addPage := func(p string) {
		if !seenPage[p] {
			seenPage[p] = true
			pages = append(pages, p)
		}
	}
	for _, u := range sm.URLs {
		path := strings.TrimPrefix(u.Loc, siteBase)
		if path == "" {
			path = "/"
		}
		addPage(path)
	}
	for _, extra := range []string{"/resultat", "/budsjett?omrade=0", "/partier?tema=demokratisk-apenhet"} {
		addPage(extra)
	}

	hrefRe := regexp.MustCompile(`href=(?:"([^"]*)"|'([^']*)')`)
	checked := 0
	for _, page := range pages {
		baseURL, err := url.Parse(page)
		if err != nil {
			t.Fatalf("parse page URL %q: %v", page, err)
		}
		body := fetch(page)
		for _, m := range hrefRe.FindAllStringSubmatch(body, -1) {
			rawHref := m[1]
			if rawHref == "" {
				rawHref = m[2]
			}
			rawHref = html.UnescapeString(rawHref)
			if !strings.Contains(rawHref, "#") {
				continue
			}
			u, err := url.Parse(rawHref)
			if err != nil {
				t.Errorf("%s: invalid href %q: %v", page, rawHref, err)
				continue
			}
			if u.Scheme != "" || u.Host != "" {
				if u.Scheme+"://"+u.Host != siteBase {
					continue // external link
				}
			}
			resolved := baseURL.ResolveReference(u)
			frag := resolved.Fragment
			if frag == "" {
				t.Errorf("%s: empty fragment in href %q", page, rawHref)
				continue
			}
			// Skip ONLY dynamic client-side quiz fragments on / handled by quiz.js.
			if resolved.Path == "/" && (strings.HasPrefix(frag, "utsagn-") || strings.HasPrefix(frag, "dim-")) {
				continue
			}
			target := resolved.Path
			if target == "" {
				target = "/"
			}
			if resolved.RawQuery != "" {
				target += "?" + resolved.RawQuery
			}
			targetBody := fetch(target)
			idRe := regexp.MustCompile(`id=["']` + regexp.QuoteMeta(frag) + `["']`)
			if !idRe.MatchString(targetBody) {
				t.Errorf("%s: href %q targets %s#%s, but id=%q is missing in %s",
					page, rawHref, target, frag, frag, target)
			}
			checked++
		}
	}

	if checked == 0 {
		t.Fatal("checked 0 internal fragment links")
	}

	bidra := fetch("/bidra")
	if !strings.Contains(bidra, `href="/metode#kildehierarki"`) {
		t.Error("/bidra does not link to /metode#kildehierarki")
	}
	metode := fetch("/metode")
	if !strings.Contains(metode, `id="kildehierarki"`) {
		t.Error("/metode is missing id=\"kildehierarki\"")
	}
	t.Logf("crawled %d pages, verified %d internal fragment links", len(pages), checked)
}
