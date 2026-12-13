package server

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func decodeAndCheckOGPNG(t *testing.T, path string, body []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("GET %s: png.Decode failed: %v", path, err)
	}
	b := img.Bounds()
	if b.Dx() != 1200 || b.Dy() != 630 {
		t.Fatalf("GET %s: dimensions = %dx%d, want 1200x630", path, b.Dx(), b.Dy())
	}
	// Verify non-blank variance: sample across the canvas and ensure we have
	// multiple distinct colours and meaningful ink coverage in header, body, and footer.
	bg := img.At(1180, 500)
	distinct := map[color.RGBA]struct{}{}
	inkTop, inkMid, inkBot := 0, 0, 0
	for y := 0; y < 630; y += 3 {
		for x := 0; x < 1200; x += 3 {
			c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			distinct[c] = struct{}{}
			if c != color.RGBAModel.Convert(bg).(color.RGBA) {
				switch {
				case y < 180:
					inkTop++
				case y < 500:
					inkMid++
				default:
					inkBot++
				}
			}
		}
	}
	if len(distinct) < 8 {
		t.Errorf("GET %s: only %d distinct colours (expected anti-aliased editorial card)", path, len(distinct))
	}
	if inkTop < 100 || inkMid < 100 || inkBot < 50 {
		t.Errorf("GET %s: sparse visual regions top=%d mid=%d bot=%d (card looks blank)", path, inkTop, inkMid, inkBot)
	}
	return img
}

func TestOGSiteCardPNG(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/og/site.png", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("GET /og/site.png status = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control = %q, want public, max-age=86400", cc)
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Error("missing ETag header on /og/site.png")
	}
	decodeAndCheckOGPNG(t, "/og/site.png", w.Body.Bytes())

	// Conditional GET with matching ETag returns 304 Not Modified.
	req304 := httptest.NewRequest("GET", "/og/site.png", nil)
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	h.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Errorf("conditional GET /og/site.png status = %d, want 304", w304.Code)
	}
	if w304.Body.Len() != 0 {
		t.Errorf("304 response body len = %d, want 0", w304.Body.Len())
	}
}

func TestOGSideCardsAllEditorialSlugs(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	slugs := []string{
		"sammenlign", "sagt-og-stemt", "folg-pengene", "budsjett", "penger", "personer",
		"partier", "metode", "data", "resultat", "utforsk", "kart",
		"stemmer", "tidslinje", "rommet", "makt", "eierskap", "bidra", "om", "na",
	}
	seenETags := map[string]string{}
	for _, slug := range slugs {
		path := "/og/side/" + slug + ".png"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", path, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); ct != "image/png" {
			t.Errorf("GET %s Content-Type = %q, want image/png", path, ct)
		}
		decodeAndCheckOGPNG(t, path, w.Body.Bytes())
		etag := w.Header().Get("ETag")
		if etag == "" {
			t.Errorf("GET %s missing ETag", path)
		}
		if prev, dup := seenETags[etag]; dup {
			t.Errorf("GET %s produced identical PNG ETag as %s", path, prev)
		}
		seenETags[etag] = path
	}
}

func TestOGNaCardPNG(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/og/na.png", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("GET /og/na.png status = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control = %q, want public, max-age=86400", cc)
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Error("missing ETag header on /og/na.png")
	}
	decodeAndCheckOGPNG(t, "/og/na.png", w.Body.Bytes())

	req304 := httptest.NewRequest(http.MethodGet, "/og/na.png", nil)
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	h.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Errorf("conditional GET /og/na.png status = %d, want 304", w304.Code)
	}
}

func TestOGStatementCards(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	nums := []int{1, 12, 52, 60}
	seenETags := map[string]int{}
	for _, n := range nums {
		path := fmt.Sprintf("/og/utsagn/%d.png", n)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", path, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); ct != "image/png" {
			t.Errorf("GET %s Content-Type = %q, want image/png", path, ct)
		}
		decodeAndCheckOGPNG(t, path, w.Body.Bytes())
		etag := w.Header().Get("ETag")
		if prev, dup := seenETags[etag]; dup {
			t.Errorf("statement %d and %d produced identical PNG", n, prev)
		}
		seenETags[etag] = n
	}
}

func TestOGPartyCards(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	wantAccent := map[string]color.RGBA{
		"ap":   {0xd7, 0x26, 0x3d, 0xff},
		"frp":  {0x1f, 0x4b, 0x99, 0xff},
		"h":    {0x2f, 0x6f, 0xd0, 0xff},
		"krf":  {0xe3, 0xb5, 0x05, 0xff},
		"mdg":  {0x2f, 0x7d, 0x32, 0xff},
		"rodt": {0x8e, 0x1b, 0x23, 0xff},
		"sp":   {0x6b, 0x8e, 0x23, 0xff},
		"sv":   {0xc1, 0x46, 0x2f, 0xff},
		"v":    {0x0f, 0x8f, 0x8a, 0xff},
	}
	seenETags := map[string]string{}
	for _, p := range data.Store.Parties {
		path := "/og/parti/" + p.ID + ".png"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", path, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); ct != "image/png" {
			t.Errorf("GET %s Content-Type = %q, want image/png", path, ct)
		}
		img := decodeAndCheckOGPNG(t, path, w.Body.Bytes())
		// Verify the top accent strip uses the party's canonical colour.
		gotStrip := color.RGBAModel.Convert(img.At(600, 6)).(color.RGBA)
		if want, ok := wantAccent[p.ID]; ok && gotStrip != want {
			t.Errorf("GET %s top accent strip = %+v, want %+v", path, gotStrip, want)
		}
		etag := w.Header().Get("ETag")
		if prev, dup := seenETags[etag]; dup {
			t.Errorf("party %s and %s produced identical PNG", p.ID, prev)
		}
		seenETags[etag] = p.ID
	}
}

func TestOGInvalidRoutesReturn404(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	badPaths := []string{
		"/og/side/finnes-ikke.png",
		"/og/side/sagt-og-stemt",
		"/og/side/evil.svg",
		"/og/utsagn/0.png",
		"/og/utsagn/-1.png",
		"/og/utsagn/43.png",
		"/og/utsagn/9999.png",
		"/og/utsagn/abc.png",
		"/og/utsagn/01.png",
		"/og/utsagn/1",
		"/og/parti/ukjent.png",
		"/og/parti/AP.png",
		"/og/parti/ap",
		"/og/unknown.png",
	}
	for _, p := range badPaths {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", p, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct == "image/png" {
			t.Errorf("GET %s returned image/png on 404", p)
		}
	}
}

func TestOGConcurrentRequestsRaceFree(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	paths := []string{
		"/og/site.png",
		"/og/side/folg-pengene.png",
		"/og/side/sagt-og-stemt.png",
		"/og/utsagn/1.png",
		"/og/parti/ap.png",
		"/og/parti/rodt.png",
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(paths)*6)
	for _, p := range paths {
		for range 6 {
			wg.Add(1)
			go func(target string) {
				defer wg.Done()
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
				if w.Code != http.StatusOK {
					errs <- fmt.Errorf("%s: status %d", target, w.Code)
					return
				}
				if w.Header().Get("Content-Type") != "image/png" {
					errs <- fmt.Errorf("%s: content-type %q", target, w.Header().Get("Content-Type"))
					return
				}
				if _, err := png.Decode(bytes.NewReader(w.Body.Bytes())); err != nil {
					errs <- fmt.Errorf("%s: png decode: %v", target, err)
				}
			}(p)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestOGMetaTagsWiredOnEveryPublicPage(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	ogImageRe := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`)
	ogAltRe := regexp.MustCompile(`<meta property="og:image:alt" content="([^"]+)">`)

	cases := []struct {
		page      string
		wantImage string
	}{
		{"/", siteBase + "/og/site.png"},
		{"/personvern", siteBase + "/og/site.png"},
		{"/sammenlign", siteBase + "/og/side/sammenlign.png"},
		{"/sagt-og-stemt", siteBase + "/og/side/sagt-og-stemt.png"},
		{"/folg-pengene", siteBase + "/og/side/folg-pengene.png"},
		{"/budsjett", siteBase + "/og/side/budsjett.png"},
		{"/penger", siteBase + "/og/side/penger.png"},
		{"/personer", siteBase + "/og/side/personer.png"},
		{"/partier", siteBase + "/og/side/partier.png"},
		{"/metode", siteBase + "/og/side/metode.png"},
		{"/data", siteBase + "/og/side/data.png"},
		{"/resultat", siteBase + "/og/side/resultat.png"},
		{"/utforsk", siteBase + "/og/side/utforsk.png"},
		{"/kart", siteBase + "/og/side/kart.png"},
		{"/stemmer", siteBase + "/og/side/stemmer.png"},
		{"/tidslinje", siteBase + "/og/side/tidslinje.png"},
		{"/rommet", siteBase + "/og/side/rommet.png"},
		{"/makt", siteBase + "/og/side/makt.png"},
		{"/eierskap", siteBase + "/og/side/eierskap.png"},
		{"/bidra", siteBase + "/og/side/bidra.png"},
		{"/om", siteBase + "/og/side/om.png"},
		{"/na", siteBase + "/og/na.png"},
		{"/utsagn/1", siteBase + "/og/utsagn/1.png"},
		{"/utsagn/52", siteBase + "/og/utsagn/52.png"},
		{"/parti/ap", siteBase + "/og/parti/ap.png"},
		{"/parti/rodt", siteBase + "/og/parti/rodt.png"},
		{"/person/ABIR", siteBase + "/og/person/ABIR.png"},
		{"/person/B%C3%85H", siteBase + "/og/person/B%C3%85H.png"},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.page, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.page, w.Code)
		}
		body := w.Body.String()
		m := ogImageRe.FindStringSubmatch(body)
		if m == nil {
			t.Errorf("GET %s missing og:image meta tag", tc.page)
			continue
		}
		if m[1] != tc.wantImage {
			t.Errorf("GET %s og:image = %q, want %q", tc.page, m[1], tc.wantImage)
		}
		for _, want := range []string{
			`<meta property="og:image:width" content="1200">`,
			`<meta property="og:image:height" content="630">`,
			`<meta name="twitter:card" content="summary_large_image">`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing %s", tc.page, want)
			}
		}
		alt := ogAltRe.FindStringSubmatch(body)
		if alt == nil || len(strings.TrimSpace(alt[1])) < 10 {
			t.Errorf("GET %s missing meaningful og:image:alt", tc.page)
		}

		// Verify the advertised og:image URL resolves to HTTP 200 image/png.
		imgPath := strings.TrimPrefix(m[1], siteBase)
		iw := httptest.NewRecorder()
		h.ServeHTTP(iw, httptest.NewRequest("GET", imgPath, nil))
		if iw.Code != http.StatusOK || iw.Header().Get("Content-Type") != "image/png" {
			t.Errorf("GET %s (from %s): status=%d ct=%q", imgPath, tc.page, iw.Code, iw.Header().Get("Content-Type"))
		}
	}

	// 404 page has empty Image and must fall back cleanly to twitter:card summary.
	w404 := httptest.NewRecorder()
	h.ServeHTTP(w404, httptest.NewRequest("GET", "/finnes-ikke-test-route", nil))
	if w404.Code != http.StatusNotFound {
		t.Fatalf("404 check status = %d, want 404", w404.Code)
	}
	b404 := w404.Body.String()
	if strings.Contains(b404, `property="og:image"`) {
		t.Error("404 page should not emit og:image")
	}
	if !strings.Contains(b404, `<meta name="twitter:card" content="summary">`) {
		t.Error("404 page should fall back to twitter:card=summary")
	}
}

func TestReceiptCopyMarkupOnSagtOgStemtAndStatement(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. /sagt-og-stemt: every .ss-card has a unique deterministic id and matching copy button.
	vm := buildSagtStemtView(data.Store, SnapshotDate)
	wSS := httptest.NewRecorder()
	h.ServeHTTP(wSS, httptest.NewRequest("GET", "/sagt-og-stemt", nil))
	if wSS.Code != http.StatusOK {
		t.Fatalf("GET /sagt-og-stemt status = %d, want 200", wSS.Code)
	}
	bodySS := wSS.Body.String()

	cardIDRe := regexp.MustCompile(`<article class="ss-card [^"]*" id="(ss-[a-z]+-\d+)">`)
	copyBtnRe := regexp.MustCompile(`<button type="button" class="receipt-copy-btn" data-copy-fragment="(ss-[a-z]+-\d+)" aria-label="(Kopier lenke til [^"]+, utsagn \d+)">Kopier lenke</button>`)

	cardMatches := cardIDRe.FindAllStringSubmatch(bodySS, -1)
	btnMatches := copyBtnRe.FindAllStringSubmatch(bodySS, -1)

	if len(cardMatches) != vm.TotalRows {
		t.Errorf("/sagt-og-stemt: found %d .ss-card ids, want %d", len(cardMatches), vm.TotalRows)
	}
	if len(btnMatches) != vm.TotalRows {
		t.Errorf("/sagt-og-stemt: found %d receipt-copy-btn buttons with distinct aria-label, want %d", len(btnMatches), vm.TotalRows)
	}
	seenIDs := map[string]bool{}
	seenLabels := map[string]bool{}
	for i, m := range cardMatches {
		id := m[1]
		if seenIDs[id] {
			t.Errorf("/sagt-og-stemt: duplicate card id %q", id)
		}
		seenIDs[id] = true
		if i < len(btnMatches) {
			if btnMatches[i][1] != id {
				t.Errorf("/sagt-og-stemt: card %d has id %q but button targets %q", i, id, btnMatches[i][1])
			}
			label := btnMatches[i][2]
			if seenLabels[label] {
				t.Errorf("/sagt-og-stemt: duplicate receipt button aria-label %q", label)
			}
			seenLabels[label] = true
		}
	}
	if !strings.Contains(bodySS, `aria-live="polite"`) || !strings.Contains(bodySS, `sr-only`) {
		t.Error("/sagt-og-stemt missing aria-live=\"polite\" .sr-only status element")
	}
	if !strings.Contains(bodySS, `/static/js/receipt-copy.js?v=`) {
		t.Error("/sagt-og-stemt does not load versioned /static/js/receipt-copy.js")
	}

	// 2. /utsagn/1: every .party-card keeps id="party-<id>" and gets matching copy button with distinct aria-label.
	wSt := httptest.NewRecorder()
	h.ServeHTTP(wSt, httptest.NewRequest("GET", "/utsagn/1", nil))
	if wSt.Code != http.StatusOK {
		t.Fatalf("GET /utsagn/1 status = %d, want 200", wSt.Code)
	}
	bodySt := wSt.Body.String()

	partyCardRe := regexp.MustCompile(`<div class="card party-card" id="(party-[a-z]+)">`)
	partyBtnRe := regexp.MustCompile(`<button type="button" class="receipt-copy-btn" data-copy-fragment="(party-[a-z]+)" aria-label="(Kopier lenke til [^"]+, utsagn 1)">Kopier lenke</button>`)

	pCards := partyCardRe.FindAllStringSubmatch(bodySt, -1)
	pBtns := partyBtnRe.FindAllStringSubmatch(bodySt, -1)
	if len(pCards) == 0 {
		t.Fatal("/utsagn/1: found 0 party cards")
	}
	if len(pBtns) != len(pCards) {
		t.Errorf("/utsagn/1: found %d receipt-copy-btn buttons with distinct aria-label for %d party cards", len(pBtns), len(pCards))
	}
	seenPartyLabels := map[string]bool{}
	for i, m := range pCards {
		if i < len(pBtns) {
			if pBtns[i][1] != m[1] {
				t.Errorf("/utsagn/1: party card %d has id %q but button targets %q", i, m[1], pBtns[i][1])
			}
			label := pBtns[i][2]
			if seenPartyLabels[label] {
				t.Errorf("/utsagn/1: duplicate receipt button aria-label %q", label)
			}
			seenPartyLabels[label] = true
		}
	}
	if !strings.Contains(bodySt, `aria-live="polite"`) || !strings.Contains(bodySt, `sr-only`) {
		t.Error("/utsagn/1 missing aria-live=\"polite\" .sr-only status element")
	}
	if !strings.Contains(bodySt, `/static/js/receipt-copy.js?v=`) {
		t.Error("/utsagn/1 does not load versioned /static/js/receipt-copy.js")
	}

	// 3. Static JS file is served cleanly, guards decodeURIComponent, and registers hashchange before init call.
	wJS := httptest.NewRecorder()
	h.ServeHTTP(wJS, httptest.NewRequest("GET", "/static/js/receipt-copy.js", nil))
	if wJS.Code != http.StatusOK {
		t.Fatalf("GET /static/js/receipt-copy.js status = %d, want 200", wJS.Code)
	}
	jsBody := wJS.Body.String()
	for _, want := range []string{"data-copy-fragment", "Lenke kopiert", "Kopier lenke"} {
		if !strings.Contains(jsBody, want) {
			t.Errorf("/static/js/receipt-copy.js missing %q", want)
		}
	}
	if !regexp.MustCompile(`(?s)try\s*\{[^}]*decodeURIComponent\([^)]+\)[^}]*\}\s*catch\s*\([^)]*\)\s*\{\s*return;\s*\}`).MatchString(jsBody) {
		t.Error("/static/js/receipt-copy.js must guard decodeURIComponent with try/catch returning early")
	}
	hashchangePos := strings.Index(jsBody, `window.addEventListener("hashchange", revealHashTarget)`)
	readyStatePos := strings.Index(jsBody, `document.readyState`)
	if hashchangePos < 0 || readyStatePos < 0 || hashchangePos > readyStatePos {
		t.Errorf("/static/js/receipt-copy.js must register hashchange listener before init readyState check (hashchange=%d readyState=%d)", hashchangePos, readyStatePos)
	}

	// 4. statement.css clears .sticky-context on desktop and mobile (<=480px) using spacing tokens.
	wCSS := httptest.NewRecorder()
	h.ServeHTTP(wCSS, httptest.NewRequest("GET", "/static/css/statement.css", nil))
	if wCSS.Code != http.StatusOK {
		t.Fatalf("GET /static/css/statement.css status = %d, want 200", wCSS.Code)
	}
	cssBody := wCSS.Body.String()
	if !regexp.MustCompile(`(?s)\.party-card\s*\{[^}]*scroll-margin-top:\s*calc\(var\(--sp-9\)\s*\+\s*var\(--sp-6\)\)`).MatchString(cssBody) {
		t.Error("/static/css/statement.css: .party-card scroll-margin-top must use calc(var(--sp-9) + var(--sp-6)) on desktop")
	}
	if !regexp.MustCompile(`(?s)@media\s*\(max-width:\s*480px\)\s*\{[^}]*\.party-card\s*\{[^}]*scroll-margin-top:\s*calc\(var\(--sp-9\)\s*\+\s*var\(--sp-8\)\)`).MatchString(cssBody) {
		t.Error("/static/css/statement.css: .party-card scroll-margin-top must use calc(var(--sp-9) + var(--sp-8)) at <= 480px")
	}
}

func TestOGPersonCardsAndInvalid404(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)))

	cases := []struct {
		path       string
		wantAccent color.RGBA
	}{
		{"/og/person/ABIR.png", ogPartyPalette["v"].strip},
		{"/og/person/B%C3%85H.png", ogPartyPalette["frp"].strip},
	}
	seenETags := map[string]string{}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "image/png" {
			t.Errorf("GET %s Content-Type = %q, want image/png", tc.path, ct)
		}
		img := decodeAndCheckOGPNG(t, tc.path, w.Body.Bytes())
		gotStrip := color.RGBAModel.Convert(img.At(600, 6)).(color.RGBA)
		if gotStrip != tc.wantAccent {
			t.Errorf("GET %s top accent strip = %+v, want %+v", tc.path, gotStrip, tc.wantAccent)
		}
		etag := w.Header().Get("ETag")
		if etag == "" {
			t.Errorf("GET %s missing ETag", tc.path)
		}
		if prev, dup := seenETags[etag]; dup {
			t.Errorf("%s and %s produced identical PNG ETag", tc.path, prev)
		}
		seenETags[etag] = tc.path
	}

	for _, bad := range []string{
		"/og/person/UKJENT99.png",
		"/og/person/abir.png",
		"/og/person/ABIR",
		"/og/person/ABIR.svg",
		"/og/person/.png",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, bad, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", bad, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct == "image/png" {
			t.Errorf("GET %s returned image/png on 404", bad)
		}
	}
}

func TestOGStoreBoundedLRUCache(t *testing.T) {
	store := newOGStoreWithCap(data.Store, 2)
	spec := ogCardSpec{
		Kicker:      "TEST",
		Headline:    "Test",
		Subtitle:    "Sub",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
	}
	store.getOrRender("k1", spec)
	store.getOrRender("k2", spec)
	// Touch k1 so k2 becomes least recently used.
	store.getOrRender("k1", spec)
	store.getOrRender("k3", spec)

	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.cache) != 2 || store.lru.Len() != 2 {
		t.Fatalf("cache len = %d (lru=%d), want 2", len(store.cache), store.lru.Len())
	}
	if _, ok := store.cache["k1"]; !ok {
		t.Error("expected hot key k1 to remain in LRU cache")
	}
	if _, ok := store.cache["k2"]; ok {
		t.Error("expected least-recently-used key k2 to be evicted")
	}
	if _, ok := store.cache["k3"]; !ok {
		t.Error("expected newly inserted key k3 to be in LRU cache")
	}
}
