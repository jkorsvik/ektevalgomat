package server

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

func getLobby(t *testing.T, target string) string {
	t.Helper()
	h := New(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
	if w.Code != 200 {
		t.Fatalf("%s answered %d, want 200", target, w.Code)
	}
	return w.Body.String()
}

func TestLobbyDefaultPageHasRealCountsAndNewestFirst(t *testing.T) {
	view := buildLobbyView(data.Lobby(), url.Values{})
	if view.TotalRecords != 1368 || view.TotalMatches != 1368 {
		t.Fatalf("lobby totals = %d/%d, want 1368/1368", view.TotalMatches, view.TotalRecords)
	}
	if len(view.Meetings) != lobbyPageSize || view.From != 1 || view.To != 50 || view.Pages != 28 {
		t.Fatalf("first page is %d rows, %d–%d, %d pages", len(view.Meetings), view.From, view.To, view.Pages)
	}
	if view.Meetings[0].DateLabel != "12.11.2026" || view.Meetings[0].PartyName != "Rødt" {
		t.Errorf("newest meeting is wrong: %+v", view.Meetings[0])
	}
	if view.PreviousHref != "" || view.NextHref == "" {
		t.Error("first page has the wrong pagination links")
	}
	if len(view.Sources) != 2 || view.Sources[0].Records != 879 || view.Sources[1].Records != 489 {
		t.Errorf("source coverage drifted: %+v", view.Sources)
	}
}

func TestLobbySearchUsesAllWordsAndMatchesPeopleAndTopics(t *testing.T) {
	for _, query := range []string{"tannhelse", "Moxnes", "tannhelse Rødt"} {
		view := buildLobbyView(data.Lobby(), url.Values{"q": []string{query}})
		if view.TotalMatches == 0 || len(view.Meetings) == 0 {
			t.Fatalf("%q returned no meetings", query)
		}
		for _, meeting := range view.Meetings {
			haystack := strings.ToLower(strings.Join([]string{
				meeting.PartyName, meeting.Topic, meeting.ExternalText, meeting.PartyParticipants,
			}, " "))
			for _, word := range strings.Fields(strings.ToLower(query)) {
				if !strings.Contains(haystack, word) {
					t.Errorf("%q result does not contain %q: %+v", query, word, meeting)
				}
			}
		}
	}
}

func TestLobbyPartyAndYearFiltersKeepSourcePrecision(t *testing.T) {
	mdg := buildLobbyView(data.Lobby(), url.Values{"parti": []string{"mdg"}})
	if mdg.TotalMatches != 489 {
		t.Fatalf("MDG filter has %d meetings, want 489", mdg.TotalMatches)
	}
	for _, meeting := range mdg.Meetings {
		if meeting.PartyID != "mdg" {
			t.Errorf("MDG filter leaked %s", meeting.PartyID)
		}
	}
	year := buildLobbyView(data.Lobby(), url.Values{"parti": []string{"mdg"}, "aar": []string{"2025"}})
	if year.TotalMatches != 5 || len(year.Meetings) != 5 {
		t.Fatalf("MDG 2025 has %d meetings, want 5", year.TotalMatches)
	}
	if year.Meetings[0].DateLabel != "Uke 7, 2025" || year.Meetings[1].DateLabel != "Uke 5, 2025" {
		t.Errorf("week ordering or precision is wrong: %q then %q", year.Meetings[0].DateLabel, year.Meetings[1].DateLabel)
	}
}

func TestLobbyPaginationPreservesFiltersAndClampsTheLastPage(t *testing.T) {
	view := buildLobbyView(data.Lobby(), url.Values{
		"parti": []string{"rodt"}, "aar": []string{"2026"}, "side": []string{"2"},
	})
	if view.Page != 2 || view.From != 51 || view.To != 100 {
		t.Fatalf("second page = %d, %d–%d", view.Page, view.From, view.To)
	}
	for _, href := range []string{view.PreviousHref, view.NextHref} {
		parsed, err := url.Parse(href)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Query().Get("parti") != "rodt" || parsed.Query().Get("aar") != "2026" {
			t.Errorf("pagination dropped filters: %q", href)
		}
	}
	last := buildLobbyView(data.Lobby(), url.Values{"side": []string{"999"}})
	if last.Page != 28 || last.From != 1351 || last.To != 1368 || len(last.Meetings) != 18 {
		t.Fatalf("clamped last page = %d, %d–%d, %d rows", last.Page, last.From, last.To, len(last.Meetings))
	}
	if last.NextHref != "" || last.PreviousHref == "" {
		t.Error("last page has the wrong pagination links")
	}
}

func TestLobbyEmptyResultDoesNotInventMeetings(t *testing.T) {
	view := buildLobbyView(data.Lobby(), url.Values{"q": []string{"no-such-meeting-xyz"}})
	if view.TotalMatches != 0 || len(view.Meetings) != 0 || view.From != 0 || view.To != 0 {
		t.Fatalf("empty search produced rows: %+v", view)
	}
	if view.Page != 1 || view.Pages != 1 || view.Summary != "Ingen møter passer til dette søket." {
		t.Errorf("empty result state is wrong: %+v", view)
	}
}

func TestLobbyMarksMissingSourceFieldsInsteadOfGuessing(t *testing.T) {
	index := data.Lobby()
	index.Meetings = []data.LobbyMeeting{{
		ID: "mdg-test", Source: "mdg", PartyID: "mdg", Year: 2025, Week: 1,
		DateLabel: "Uke 1, 2025", Organisation: "Bellona", Topic: "", PartyParticipants: "",
	}}
	view := buildLobbyView(index, url.Values{})
	if len(view.Meetings) != 1 {
		t.Fatal("fixture meeting is missing")
	}
	meeting := view.Meetings[0]
	if meeting.Topic != "Tema ikke oppgitt" || meeting.PartyParticipants != "Ikke oppgitt" {
		t.Errorf("missing fields were rewritten: %+v", meeting)
	}
	if meeting.DateLabel != "Uke 1, 2025" {
		t.Errorf("week precision was changed: %q", meeting.DateLabel)
	}
}

func TestLobbyRenderedPageStatesCoverageAndHasNoScript(t *testing.T) {
	body := getLobby(t, "/lobby?q=tannhelse&parti=rodt&aar=2026&external=https%3A%2F%2Fevil.example")
	for _, want := range []string{
		"<h1>Hvem møter hvem?</h1>",
		"Dette er ikke et nasjonalt lobbyregister.",
		"Det betyr ikke at de ikke har møter",
		"879 møter", "489 møter",
		`action="/lobby#moter"`, "Partiets register", "Last ned CSV",
		"Stortinget ba i 2026 om en utredning",
		"Spørsmålet:", "Kilden:", "Det som mangler:",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered lobby page is missing %q", want)
		}
	}
	for _, unwanted := range []string{"<canvas", "<script", "evil.example"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("unexpected content in lobby page: %q", unwanted)
		}
	}
	if strings.Contains(body, `value="`+strconv.Itoa(2025)+`" selected`) {
		t.Error("the year filter drifted from 2026")
	}
}

func TestLobbyOpenDataExportCanBeReadBack(t *testing.T) {
	body := getLobby(t, "/data/moter.json")
	var export struct {
		SchemaVersion int                 `json:"schema_version"`
		SnapshotDate  string              `json:"snapshot_date"`
		Dataset       string              `json:"dataset"`
		Licence       string              `json:"licence"`
		Count         int                 `json:"count"`
		Sources       []data.LobbySource  `json:"sources"`
		Items         []data.LobbyMeeting `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("moter.json is not valid JSON: %v", err)
	}
	if export.SchemaVersion != 1 || export.Dataset != "moter" || export.SnapshotDate != data.Lobby().GeneratedAt {
		t.Errorf("export envelope drifted: %+v", export)
	}
	if export.Count != 1368 || len(export.Items) != 1368 || len(export.Sources) != 2 {
		t.Errorf("export count=%d items=%d sources=%d", export.Count, len(export.Items), len(export.Sources))
	}
	if export.Licence == licenceNote {
		t.Error("the parties' meeting text was incorrectly labelled as this project's AGPL content")
	}
	if export.Items[0].Date != "2026-11-12" {
		t.Errorf("first exported meeting drifted: %+v", export.Items[0])
	}
	dataPage := getLobby(t, "/data")
	for _, want := range []string{`href="/data/moter.json"`, "selvrapportert", "ikke et nasjonalt lobbyregister"} {
		if !strings.Contains(dataPage, want) {
			t.Errorf("/data does not explain the meeting export: missing %q", want)
		}
	}
}
