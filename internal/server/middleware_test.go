package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestSecurityHeadersAllowOnlySameOriginForms(t *testing.T) {
	handler := withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/utforsk", nil))
	csp := recorder.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "form-action 'self'") {
		t.Errorf("CSP blocks the read-only statement finder: %s", csp)
	}
	if strings.Contains(csp, "form-action 'none'") || strings.Contains(csp, "form-action *") {
		t.Errorf("form-action must be same-origin only: %s", csp)
	}
}

func TestSecurityHeadersStrictCSPAndReferrerPolicy(t *testing.T) {
	handler := withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))

	csp := recorder.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "'unsafe-inline'") {
		t.Errorf("CSP must not contain 'unsafe-inline': %s", csp)
	}
	if !strings.Contains(csp, "script-src 'self';") && !strings.HasSuffix(csp, "script-src 'self'") {
		t.Errorf("CSP must enforce script-src 'self': %s", csp)
	}

	gotRef := recorder.Header().Get("Referrer-Policy")
	wantRef := "strict-origin-when-cross-origin"
	if gotRef != wantRef {
		t.Errorf("Referrer-Policy = %q, want %q", gotRef, wantRef)
	}
}

func TestNoJSStaticScriptServed(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/static/js/no-js.js", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /static/js/no-js.js status = %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), "document.body.classList.remove('no-js')") {
		t.Errorf("GET /static/js/no-js.js unexpected body: %q", w.Body.String())
	}
}

var scriptOpenTagRe = regexp.MustCompile(`(?i)<script\b[^>]*>`)
var scriptSrcAttrRe = regexp.MustCompile(`(?i)\bsrc\s*=`)
var scriptJSONTypeRe = regexp.MustCompile(`(?i)\btype\s*=\s*["']application/json["']`)

func TestNoRenderedHTMLRouteEmitsInlineExecutableScript(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	routes := []string{
		"/",
		"/utforsk",
		"/utsagn/1",
		"/partier",
		"/parti/ap",
		"/personer",
		"/stemmer",
		"/kart",
		"/penger",
		"/eierskap",
		"/tidslinje",
		"/rommet",
		"/makt",
		"/sagt-og-stemt",
		"/folg-pengene",
		"/budsjett",
		"/metode",
		"/data",
		"/bidra",
		"/om",
		"/personvern",
		"/resultat",
	}
	for _, route := range routes {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", route, w.Code)
		}
		body := w.Body.String()
		for _, tag := range scriptOpenTagRe.FindAllString(body, -1) {
			if scriptSrcAttrRe.MatchString(tag) {
				continue
			}
			if !scriptJSONTypeRe.MatchString(tag) {
				t.Errorf("%s emits inline executable script tag under strict CSP: %s", route, tag)
			}
		}
		if route == "/" || route == "/resultat" {
			if !strings.Contains(body, `/static/js/no-js.js?v=`) {
				t.Errorf("%s does not load versioned /static/js/no-js.js", route)
			}
		}
	}
}
