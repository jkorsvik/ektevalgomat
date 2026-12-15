package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type dailyMetrics struct {
	Date               string            `json:"date"`
	PageViews          map[string]uint64 `json:"page_views"`
	QuizCompletions    uint64            `json:"quiz_completions"`
	ZeroResultSearches uint64            `json:"zero_result_searches"`
	ShareActions       uint64            `json:"share_actions"`
}

// Metrics holds UTC daily totals. A configured file belongs to one server
// process and contains one JSON line per day with recorded activity.
type Metrics struct {
	mu    sync.Mutex
	path  string
	days  map[string]*dailyMetrics
	dirty bool
	now   func() time.Time
}

func NewMetrics(path string) (*Metrics, error) {
	m := &Metrics{path: path, days: make(map[string]*dailyMetrics), now: time.Now}
	if path == "" {
		return m, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	for {
		var day dailyMetrics
		if err := dec.Decode(&day); err != nil {
			if err == io.EOF {
				return m, nil
			}
			return nil, errors.New("invalid metrics file")
		}
		if _, err := time.Parse(time.DateOnly, day.Date); err != nil || day.PageViews == nil || m.days[day.Date] != nil {
			return nil, errors.New("invalid metrics day")
		}
		for path := range day.PageViews {
			if pageViewBucket(path) == "" {
				return nil, errors.New("invalid metrics route")
			}
		}
		m.days[day.Date] = &day
	}
}

func pageViewBucket(path string) string {
	switch path {
	case "/", "/utforsk", "/programmer", "/partier", "/personer", "/stemmer",
		"/kart", "/penger", "/folg-pengene", "/sagt-og-stemt", "/sammenlign",
		"/eierskap", "/tidslinje", "/rommet", "/makt", "/na", "/budsjett",
		"/metode", "/data", "/bidra", "/om", "/personvern", "/resultat":
		return path
	default:
		return ""
	}
}

func (m *Metrics) record(update func(*dailyMetrics)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	date := m.now().UTC().Format(time.DateOnly)
	day := m.days[date]
	if day == nil {
		day = &dailyMetrics{Date: date, PageViews: make(map[string]uint64)}
		m.days[date] = day
	}
	update(day)
	m.dirty = true
}

type pageViewResponse struct {
	http.ResponseWriter
	status int
}

func (w *pageViewResponse) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *pageViewResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (m *Metrics) countPageViews(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bucket := pageViewBucket(r.URL.Path)
		if r.Method != http.MethodGet || bucket == "" {
			next.ServeHTTP(w, r)
			return
		}
		response := &pageViewResponse{ResponseWriter: w}
		next.ServeHTTP(response, r)
		if response.status == http.StatusOK {
			m.record(func(day *dailyMetrics) { day.PageViews[bucket]++ })
		}
	})
}

func (m *Metrics) event(w http.ResponseWriter, r *http.Request) {
	// A custom header keeps ordinary cross-origin forms from emitting events.
	// This endpoint does not grant CORS access or read request payloads.
	if r.URL.RawQuery != "" || r.ContentLength != 0 {
		http.Error(w, "invalid event", http.StatusBadRequest)
		return
	}
	switch r.Header.Get("X-Funnel-Event") {
	case "quiz_complete":
		m.record(func(day *dailyMetrics) { day.QuizCompletions++ })
	case "share_copy":
		m.record(func(day *dailyMetrics) { day.ShareActions++ })
	default:
		http.Error(w, "invalid event", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Metrics) serveSnapshot(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() ||
		r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("CF-Connecting-IP") != "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	m.mu.Lock()
	date := m.now().UTC().Format(time.DateOnly)
	day := m.days[date]
	if day == nil {
		day = &dailyMetrics{Date: date, PageViews: map[string]uint64{}}
	}
	payload, err := json.Marshal(day)
	m.mu.Unlock()
	if err != nil {
		http.Error(w, "metrics unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
}

// Flush replaces the JSONL file atomically. A failed flush keeps the previous
// file intact and leaves pending totals available for a later retry.
func (m *Metrics) Flush() error {
	if m.path == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.dirty {
		return nil
	}
	dates := make([]string, 0, len(m.days))
	for date := range m.days {
		dates = append(dates, date)
	}
	sort.Strings(dates)

	f, err := os.CreateTemp(filepath.Dir(m.path), ".metrics-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, date := range dates {
		if err := enc.Encode(m.days[date]); err != nil {
			return fmt.Errorf("encode metrics: %w", err)
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), m.path); err != nil {
		return err
	}
	m.dirty = false
	return nil
}
