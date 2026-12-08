package server

import (
	"bytes"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRenderHTMLBuffersErrorWithoutPartialLeak(t *testing.T) {
	tmpl := template.Must(template.New("broken").Funcs(template.FuncMap{
		"boom": func() (string, error) {
			return "", errors.New("boom")
		},
	}).Parse(`<!doctype html><p>partial-output-before-boom</p>{{boom}}`))

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	w := httptest.NewRecorder()

	renderHTML(w, logger, "broken", tmpl, nil)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", w.Code, http.StatusInternalServerError)
	}
	if strings.Contains(w.Body.String(), "partial-output-before-boom") {
		t.Errorf("response leaked partial HTML before template failure: %q", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "internal error") {
		t.Errorf("response body = %q, want internal error message", w.Body.String())
	}
	if !strings.Contains(logBuf.String(), "render broken") {
		t.Errorf("expected error log mentioning render broken, got %q", logBuf.String())
	}
}

func TestRenderHTMLSuccessSetsContentTypeAndWritesBody(t *testing.T) {
	tmpl := template.Must(template.New("ok").Parse(`<!doctype html><h1>{{.}}</h1>`))

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	w := httptest.NewRecorder()

	renderHTML(w, logger, "ok", tmpl, "Hei")

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if got, want := w.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if got, want := w.Body.String(), "<!doctype html><h1>Hei</h1>"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if logBuf.Len() != 0 {
		t.Errorf("unexpected log output on success: %q", logBuf.String())
	}
}
