package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFunnelMetrics(t *testing.T) {
	var logs bytes.Buffer
	m, err := NewMetrics(filepath.Join(t.TempDir(), "metrics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
	h := NewWithMetrics(slog.New(slog.NewTextHandler(&logs, nil)), m)
	logs.Reset()
	const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	const private = "private-test-marker@example.invalid"
	request := func(method, path, addr, event, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = addr
		r.Header.Set("X-Funnel-Event", event)
		r.Header.Set("User-Agent", private)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Content-Security-Policy") != csp || len(w.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("%s %s returned status %d and headers %v", method, path, w.Code, w.Header())
		}
		return w.Body.String()
	}

	const local = "127.0.0.1:1234"
	const remote = "192.0.2.10:1234"
	request("GET", "/?label="+private, remote, "", "", 200)
	request("GET", "/utforsk?q="+private, remote, "", "", 200)
	request("GET", "/utforsk?q=++", remote, "", "", 200)
	request("GET", "/utforsk?q=tannhelse", remote, "", "", 200)
	request("HEAD", "/utforsk?q="+private, remote, "", "", 200)
	request("GET", "/resultat", remote, "", "", 200)
	request("GET", "/utsagn/1", remote, "", "", 200)
	request("GET", "/"+private, remote, "", "", 404)
	request("GET", "/static/css/style.css", remote, "", "", 200)
	request("POST", "/api/event", remote, "", "", 400)
	request("POST", "/api/event", remote, "quiz_complete", private, 400)
	request("POST", "/api/event?answer="+private, remote, "quiz_complete", "", 400)
	request("POST", "/api/event", remote, "quiz_complete", "", 204)
	request("POST", "/api/event", remote, "share_copy", "", 204)
	request("GET", "/internal/metrics", remote, "", "", 403)
	request("GET", "/internal/metrics", "[2001:db8::1]:1234", "", "", 403)
	request("GET", "/internal/metrics", "localhost:1234", "", "", 403)

	var day dailyMetrics
	snapshot := request("GET", "/internal/metrics", local, "", "", 200)
	if ipv6 := request("GET", "/internal/metrics", "[::1]:1234", "", "", 200); ipv6 != snapshot {
		t.Fatalf("IPv6 snapshot differs: %s", ipv6)
	}
	if err := json.Unmarshal([]byte(snapshot), &day); err != nil {
		t.Fatal(err)
	}
	wantViews := map[string]uint64{"/": 1, "/utforsk": 3, "/resultat": 1}
	if !reflect.DeepEqual(day.PageViews, wantViews) || day.ZeroResultSearches != 1 ||
		day.QuizCompletions != 1 || day.ShareActions != 1 {
		t.Fatalf("unexpected snapshot: %s", snapshot)
	}
	if err := m.Flush(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(m.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != snapshot+"\n" || strings.Contains(snapshot, private) || logs.Len() != 0 {
		t.Fatalf("unexpected persistence or request log: %s / %s", saved, &logs)
	}
}

func TestMetricsAtomicJSONL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.jsonl")
	m, err := NewMetrics(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 23, 59, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	addShare := func(day *dailyMetrics) { day.ShareActions++ }
	m.record(addShare)
	if err := m.Flush(); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()

	now = now.Add(time.Minute)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.record(addShare)
		}()
	}
	wg.Wait()
	if err := m.Flush(); err != nil {
		t.Fatal(err)
	}

	first, err := io.ReadAll(old)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(first, []byte("\n")) != 1 || bytes.Count(saved, []byte("\n")) != 2 || !bytes.HasPrefix(saved, first) {
		t.Fatalf("old file %q, replacement %q", first, saved)
	}
	reloaded, err := NewMetrics(path)
	if err != nil {
		t.Fatal(err)
	}
	for date, shares := range map[string]uint64{"2026-12-14": 1, "2026-12-15": 20} {
		if day := reloaded.days[date]; day == nil || day.ShareActions != shares {
			t.Fatalf("unexpected restored day %s: %+v", date, day)
		}
	}

	disabled, err := NewMetrics("")
	if err != nil {
		t.Fatal(err)
	}
	disabled.record(addShare)
	if err := disabled.Flush(); err != nil {
		t.Fatalf("flush with no path: %v", err)
	}
}
