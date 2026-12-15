package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"
)

// Public meeting registers published by political parties themselves.
//
// This is deliberately not called a national lobbying register. Only the named
// parties have supplied records, and a meeting in one of these lists is evidence
// that the party recorded it, not independently verified proof of lobbying.
// Participant text stays as published: resolving initials or first names would
// invent identities the source did not establish.

//go:embed lobby/meetings.json
var lobbyJSON []byte

type LobbySource struct {
	ID            string `json:"id"`
	PartyID       string `json:"party_id"`
	PartyName     string `json:"party_name"`
	RegisterName  string `json:"register_name"`
	LandingURL    string `json:"landing_url"`
	CSVURL        string `json:"csv_url"`
	SourceTier    string `json:"source_tier"`
	RetrievedAt   string `json:"retrieved_at"`
	DatePrecision string `json:"date_precision"`
	Records       int    `json:"records"`
	ExcludedRows  int    `json:"excluded_rows"`
	FirstYear     int    `json:"first_year"`
	LastYear      int    `json:"last_year"`
	FirstDate     string `json:"first_date"`
	LastDate      string `json:"last_date"`
}

type LobbyMeeting struct {
	ID                string `json:"id"`
	Source            string `json:"source"`
	PartyID           string `json:"party_id"`
	Year              int    `json:"year"`
	Date              string `json:"date"`
	Week              int    `json:"week"`
	DateLabel         string `json:"date_label"`
	Organisation      string `json:"organisation"`
	Topic             string `json:"topic"`
	Participants      string `json:"participants"`
	PartyParticipants string `json:"party_participants"`
}

type LobbyIndex struct {
	GeneratedAt string         `json:"generated_at"`
	Sources     []LobbySource  `json:"sources"`
	Meetings    []LobbyMeeting `json:"meetings"`
}

var lobbyIndex = mustLoadLobby()

func mustLoadLobby() LobbyIndex {
	var index LobbyIndex
	if err := json.Unmarshal(lobbyJSON, &index); err != nil {
		panic(fmt.Sprintf("internal/data/lobby/meetings.json is not valid: %v", err))
	}
	if index.GeneratedAt == "" || len(index.Sources) == 0 || len(index.Meetings) == 0 {
		panic("internal/data/lobby/meetings.json: empty source or meeting set")
	}
	if _, err := time.Parse("2006-01-02", index.GeneratedAt); err != nil {
		panic(fmt.Sprintf("lobby generated_at is not a date: %q", index.GeneratedAt))
	}
	sources := map[string]LobbySource{}
	for _, source := range index.Sources {
		if source.ID == "" || source.PartyName == "" || source.LandingURL == "" || source.CSVURL == "" {
			panic("lobby source is missing its identity or source URLs")
		}
		if source.DatePrecision != "day" && source.DatePrecision != "week" {
			panic(fmt.Sprintf("lobby source %s has unknown date precision %q", source.ID, source.DatePrecision))
		}
		if _, err := time.Parse("2006-01-02", source.RetrievedAt); err != nil {
			panic(fmt.Sprintf("lobby source %s has invalid retrieved_at %q", source.ID, source.RetrievedAt))
		}
		sources[source.ID] = source
	}
	seen := map[string]bool{}
	counts := map[string]int{}
	for _, meeting := range index.Meetings {
		if meeting.ID == "" || seen[meeting.ID] {
			panic(fmt.Sprintf("lobby meeting has an empty or duplicate id: %q", meeting.ID))
		}
		seen[meeting.ID] = true
		source, ok := sources[meeting.Source]
		if !ok || source.PartyID != meeting.PartyID {
			panic(fmt.Sprintf("lobby meeting %s has an unknown or mismatched source %q", meeting.ID, meeting.Source))
		}
		if meeting.Year < 2000 || meeting.DateLabel == "" {
			panic(fmt.Sprintf("lobby meeting %s is missing year or date label", meeting.ID))
		}
		if meeting.Source == "rodt" && meeting.Topic == "" {
			panic(fmt.Sprintf("lobby meeting %s lost Rødt's required topic", meeting.ID))
		}
		switch source.DatePrecision {
		case "day":
			if meeting.Week != 0 {
				panic(fmt.Sprintf("lobby meeting %s has a week on a day-precise source", meeting.ID))
			}
			parsed, err := time.Parse("2006-01-02", meeting.Date)
			if err != nil || parsed.Year() != meeting.Year {
				panic(fmt.Sprintf("lobby meeting %s has an invalid exact date %q", meeting.ID, meeting.Date))
			}
		case "week":
			if meeting.Date != "" || meeting.Week < 1 || meeting.Week > 53 {
				panic(fmt.Sprintf("lobby meeting %s manufactures or invalidates week precision", meeting.ID))
			}
		}
		counts[meeting.Source]++
	}
	for id, source := range sources {
		if counts[id] != source.Records {
			panic(fmt.Sprintf("lobby source %s declares %d records, actual %d", id, source.Records, counts[id]))
		}
	}
	return index
}

// Lobby returns the committed meeting index. Callers must not mutate it.
func Lobby() LobbyIndex { return lobbyIndex }
