package server

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// Page metadata (2026-10-13). Before this, only two pages of seventy-odd
// carried a meta description, none carried a canonical link, and none
// carried an Open Graph tag, so a shared link produced no preview card and
// a search result had no description. Found while checking the site was
// ready to be public.
//
// siteBase is the one canonical host. A page reached through any other name
// still declares this one, which is the point of a canonical link.
const siteBase = "https://ektevalgomat.no"

type pageMeta struct {
	Title       string
	Description string
	Canonical   string
	// Path is the route this page lives on. The navigation marks the current page
	// from it, so a reader can see where they are without reading the URL.
	Path string
	// Image is the canonical Open Graph preview card URL (1200×630 PNG) and
	// ImageAlt describes the card for assistive technology and link scrapers.
	Image    string
	ImageAlt string
}

func meta(title, description, path string) pageMeta {
	img, alt := ogMetaForPath(path)
	return pageMeta{
		Title:       title,
		Description: trimTo(description, 155),
		Canonical:   siteBase + path,
		Path:        path,
		Image:       img,
		ImageAlt:    alt,
	}
}

func ogMetaForPath(path string) (string, string) {
	slug := strings.TrimPrefix(path, "/")
	if spec, ok := ogSideCards[slug]; ok {
		return siteBase + "/og/side/" + slug + ".png", spec.Alt
	}
	return siteBase + "/og/site.png", ogSiteCard.Alt
}

// trimTo keeps a description near the length search engines show, and cuts
// on a word rather than mid-word.
func trimTo(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	cut := string([]rune(s)[:max])
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return cut + " …"
}

// statementSuffix says what a statement page is. A statement can be short —
// "Det bør innføres skatt på store arv." is 36 characters — and a
// description that is only the statement never says what the page offers.
const statementSuffix = " Se hva hvert parti har gjort med det, med kilde."

func statementMeta(s data.Statement) pageMeta {
	num := strconv.Itoa(s.Number)
	title := "Utsagn " + num
	if s.ShortName != "" {
		title += ": " + s.ShortName
	}
	desc := trimTo(s.Text, 105) + statementSuffix
	m := meta(title+" · Ekte valgomat", desc, "/utsagn/"+num)
	m.Image = siteBase + "/og/utsagn/" + num + ".png"
	m.ImageAlt = "Utsagn " + num + ": " + trimTo(s.Text, 120) + " · Ekte valgomat"
	return m
}

func partyMeta(p data.Party, points int) pageMeta {
	desc := "Hva " + p.Name + " sier i sitt stortingsvalgprogram 2025–2029."
	if points > 0 {
		desc += " " + strconv.Itoa(points) + " utvalgte løfter, sitert med side."
	}
	m := meta(p.Name+" · partiprogram · Ekte valgomat", desc, "/parti/"+p.ID)
	m.Image = siteBase + "/og/parti/" + p.ID + ".png"
	m.ImageAlt = p.Name + " — stortingsvalgprogram, stemmer, budsjett og partipenger · Ekte valgomat"
	return m
}

func personMeta(p data.Person, party data.Party, county string) pageMeta {
	displayName := formatPersonDisplayName(p.Name)
	escapedID := url.PathEscape(p.ID)
	path := "/person/" + escapedID

	title := displayName
	if party.Short != "" {
		title += " (" + party.Short + ")"
	}
	title += " · Ekte valgomat"

	desc := displayName + ": Stortingsrepresentant"
	if party.Name != "" {
		desc += " for " + party.Name
	}
	if county != "" {
		desc += " (" + county + ")"
	}
	desc += ". Verv, komiteer, stemmegivning, forslag og spørsmål med kilder."

	m := meta(title, desc, path)
	m.Image = siteBase + "/og/person/" + escapedID + ".png"
	alt := displayName
	if party.Name != "" {
		alt += " (" + party.Short + ")"
	}
	if county != "" {
		alt += " · " + county
	}
	m.ImageAlt = alt + " · Ekte valgomat"
	return m
}

func naMeta() pageMeta {
	m := meta(
		"Hva skjer nå på Stortinget · 2026–2027 · Ekte valgomat",
		"Siste delte voteringer, avvik fra partilinjen, nye forslag, skriftlige spørsmål, Riksrevisjonens rapporter og endringer i vervregisteret for 2026–2027.",
		"/na",
	)
	m.Image = siteBase + "/og/na.png"
	m.ImageAlt = ogNaCard.Alt
	return m
}

// navLink is one destination in the site's navigation.
type navLink struct {
	Href  string
	Label string
	Group string
}

// navLinks is the single definition of the site's navigation, and every page that a
// reader is meant to reach appears here. Before 2026-10-30 eight pages — Kartet,
// Stemmemønster, År for år, Uenigheter, Makt, Penger, Eierskap and Data — were reachable
// only from one line of small footer links, so the most substantial work on the site
// was invisible from the top of every page. A test walks the route table and fails if
// a page is missing here.
var navLinks = []navLink{
	{"/", "Valgomat", "core"},
	{"/sagt-og-stemt", "Sagt mot stemt", "core"},
	{"/folg-pengene", "Følg pengene", "core"},
	{"/sammenlign", "Sammenlign", "core"},
	{"/partier", "Partiene", "core"},
	{"/resultat", "Resultat", "core"},
	// Utforsk starts at a question-led hub. The deeper analysis pages remain
	// directly available in the menu, grouped by the question they answer.
	{"/utforsk", "Utforsk", "explore"},
	{"/na", "Hva skjer nå", "explore"},
	{"/kart", "Kartet", "explore"},
	{"/rommet", "Uenigheter", "explore"},
	{"/stemmer", "Stemmemønster", "explore"},
	{"/tidslinje", "År for år", "explore"},
	{"/personer", "Personer", "explore"},
	{"/makt", "Makt", "explore"},
	{"/lobby", "Møter", "explore"},
	{"/budsjett", "Budsjettet", "explore"},
	{"/penger", "Penger", "explore"},
	{"/eierskap", "Eierskap", "explore"},
	{"/bidra", "Bidra", "meta"},
	{"/data", "Data", "meta"},
	{"/metode", "Metode", "meta"},
	{"/om", "Om", "meta"},
}

func navGroup(name string) []navLink {
	var out []navLink
	for _, link := range navLinks {
		if link.Group == name {
			out = append(out, link)
		}
	}
	return out
}

func coreNavLinks() []navLink    { return navGroup("core") }
func exploreNavLinks() []navLink { return navGroup("explore") }
func metaNavLinks() []navLink    { return navGroup("meta") }

func isExplorePath(path string) bool {
	for _, link := range exploreNavLinks() {
		if link.Href == path {
			return true
		}
	}
	return false
}

// isNavDropdownPath reports whether path lives inside the Utforsk dropdown
// (deeper explore pages or project meta pages).
func isNavDropdownPath(path string) bool {
	if isExplorePath(path) {
		return true
	}
	for _, link := range metaNavLinks() {
		if link.Href == path {
			return true
		}
	}
	return false
}
