package data

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestLobbySnapshotHasBothSourcesAndExpectedCoverage(t *testing.T) {
	index := Lobby()
	if len(index.Meetings) != 1368 {
		t.Fatalf("lobby has %d meetings, want the reviewed snapshot's 1368", len(index.Meetings))
	}
	if len(index.Sources) != 2 {
		t.Fatalf("lobby has %d sources, want Rødt and MDG", len(index.Sources))
	}
	if _, err := time.Parse("2006-01-02", index.GeneratedAt); err != nil {
		t.Fatalf("generated_at %q is not a date", index.GeneratedAt)
	}
	want := map[string]int{"rodt": 879, "mdg": 489}
	for _, source := range index.Sources {
		if source.Records != want[source.ID] {
			t.Errorf("%s has %d records, want %d", source.ID, source.Records, want[source.ID])
		}
		if source.SourceTier != "B" {
			t.Errorf("%s is tier %q; a party's own register must be labelled B", source.ID, source.SourceTier)
		}
		if !strings.HasPrefix(source.LandingURL, "https://") || !strings.HasPrefix(source.CSVURL, "https://") {
			t.Errorf("%s has a non-HTTPS source URL", source.ID)
		}
	}
}

func TestLobbyPreservesSourcePrecisionAndParticipantText(t *testing.T) {
	var newest *LobbyMeeting
	for i := range lobbyIndex.Meetings {
		meeting := &lobbyIndex.Meetings[i]
		if meeting.ID == "rodt-da327a9d93a3868a" {
			newest = meeting
		}
		if meeting.Source == "rodt" {
			if meeting.Date == "" || meeting.Week != 0 || meeting.Participants == "" || meeting.PartyParticipants == "" {
				t.Fatalf("Rødt row %s lost exact date or participant text", meeting.ID)
			}
		}
		if meeting.Source == "mdg" {
			if meeting.Date != "" || meeting.Week == 0 || meeting.Organisation == "" && meeting.PartyParticipants == "" {
				t.Fatalf("MDG row %s lost week precision or has no participant side", meeting.ID)
			}
			lower := strings.ToLower(meeting.Organisation)
			if strings.HasPrefix(lower, "valgkamp") || strings.HasPrefix(lower, "sommerferie") {
				t.Fatalf("calendar marker imported as a meeting: %+v", meeting)
			}
		}
	}
	if newest == nil {
		t.Fatal("the reviewed newest Rødt row is missing")
	}
	if newest.Date != "2026-11-12" || newest.Topic != "Situasjonen for ukrainske flyktninger" {
		t.Errorf("newest row drifted: %+v", newest)
	}
	if newest.Participants != "Bohdan Pastukh, Tetiana Shevchenko og Tord Willumsen (Ukrainsk Flyktningorganisasjon)" {
		t.Errorf("participant text was rewritten: %q", newest.Participants)
	}
}

func TestLobbyValidationActuallyRejectsBadPrecisionAndDuplicates(t *testing.T) {
	original := lobbyJSON
	defer func() { lobbyJSON = original }()
	for _, test := range []struct {
		name   string
		mutate func(*LobbyIndex)
	}{
		{"manufactured MDG date", func(index *LobbyIndex) {
			for i := range index.Meetings {
				if index.Meetings[i].Source == "mdg" {
					index.Meetings[i].Date = "2025-02-10"
					return
				}
			}
		}},
		{"duplicate id", func(index *LobbyIndex) { index.Meetings[1].ID = index.Meetings[0].ID }},
	} {
		t.Run(test.name, func(t *testing.T) {
			var index LobbyIndex
			if err := json.Unmarshal(original, &index); err != nil {
				t.Fatal(err)
			}
			test.mutate(&index)
			mutated, err := json.Marshal(index)
			if err != nil {
				t.Fatal(err)
			}
			lobbyJSON = mutated
			defer func() {
				if recover() == nil {
					t.Error("mustLoadLobby accepted the mutation")
				}
			}()
			_ = mustLoadLobby()
		})
	}
}
