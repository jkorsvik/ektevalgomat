package server

import (
	"encoding/xml"
	"net/http"
	"strconv"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

type sitemapURL struct {
	Loc string `xml:"loc"`
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
	URLs    []sitemapURL `xml:"url"`
}

// The sitemap (2026-10-13). The site has 77 public pages and had no sitemap,
// so a crawler had to find them by following links. Every page is reachable
// by link, so nothing was hidden, but the statement pages alone are 60 URLs
// that only the front page links to.
//
// Not listed: /resultat, which shows nothing until the reader has answered
// in their own browser, and /healthz, which is for the deployment. Listing a
// page that renders empty to a crawler is a claim the page cannot keep.
//
// robots.txt is deliberately not served from here. Cloudflare serves one
// with a copyright content-signals reservation, and replacing it would drop
// that reservation. The Sitemap line belongs there instead.
func sitemap(w http.ResponseWriter, r *http.Request, ds *data.Dataset) {
	set := sitemapURLSet{}
	add := func(path string) {
		set.URLs = append(set.URLs, sitemapURL{Loc: siteBase + path})
	}
	// Derived from navLinks so a new page cannot quietly miss the sitemap: the
	// hardcoded list this replaces had lost /kart, /stemmer, /penger, /eierskap,
	// /makt, /rommet, /tidslinje and /programmer, and missed /personer on the day
	// it was added. /resultat stays out: it renders empty to a crawler.
	seen := map[string]bool{}
	for _, l := range navLinks {
		if l.Href == "/resultat" || seen[l.Href] {
			continue
		}
		add(l.Href)
		seen[l.Href] = true
	}
	for _, p := range []string{"/personvern"} {
		if !seen[p] {
			add(p)
			seen[p] = true
		}
	}
	for _, s := range ds.Statements {
		add("/utsagn/" + strconv.Itoa(s.Number))
	}
	for _, p := range ds.Parties {
		add("/parti/" + p.ID)
	}

	out, err := xml.MarshalIndent(set, "", "  ")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	if _, err := w.Write([]byte(xml.Header)); err != nil {
		return
	}
	if _, err := w.Write(append(out, '\n')); err != nil {
		return
	}
}
