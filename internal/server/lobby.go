package server

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

const lobbyPageSize = 50

type lobbySourceView struct {
	ID           string
	PartyName    string
	RegisterName string
	LandingURL   string
	CSVURL       string
	Records      int
	Coverage     string
	Precision    string
}

type lobbyPartyFilter struct {
	ID     string
	Name   string
	Active bool
}

type lobbyYearFilter struct {
	Value  string
	Active bool
}

type lobbyMeetingView struct {
	ID                     string
	PartyID                string
	PartyName              string
	DateLabel              string
	Topic                  string
	ExternalLabel          string
	ExternalText           string
	PartyParticipantsLabel string
	PartyParticipants      string
	SourceURL              string
	SourceName             string
}

type lobbyView struct {
	Meta             pageMeta
	GeneratedAt      string
	Query            string
	Party            string
	Year             string
	Filtered         bool
	Sources          []lobbySourceView
	Parties          []lobbyPartyFilter
	Years            []lobbyYearFilter
	Meetings         []lobbyMeetingView
	TotalMatches     int
	TotalRecords     int
	TotalRecordsText string
	From             int
	To               int
	Page             int
	Pages            int
	PageLabel        string
	Summary          string
	PreviousHref     string
	NextHref         string
}

func buildLobbyView(index data.LobbyIndex, query url.Values) lobbyView {
	text := strings.TrimSpace(query.Get("q"))
	party := strings.TrimSpace(query.Get("parti"))
	year := strings.TrimSpace(query.Get("aar"))
	page, _ := strconv.Atoi(query.Get("side"))
	if page < 1 {
		page = 1
	}

	sources := map[string]data.LobbySource{}
	view := lobbyView{
		Meta: meta("Møter og lobbyvirksomhet · Ekte valgomat",
			"Søk i møter registrert av Rødt og MDG: hvem som deltok, hvilket tema møtet hadde, og når det fant sted. Med direkte lenke til partienes egne registre.",
			"/lobby"),
		GeneratedAt: index.GeneratedAt,
		Query:       text, Party: party, Year: year,
		Filtered:     text != "" || party != "" || year != "",
		TotalRecords: len(index.Meetings), TotalRecordsText: thousands(len(index.Meetings)), Page: page,
	}

	for _, source := range index.Sources {
		sources[source.ID] = source
		coverage := fmt.Sprintf("%d–%d", source.FirstYear, source.LastYear)
		precision := "Eksakte datoer fra partiet."
		if source.DatePrecision == "week" {
			precision = "Uke og år, ikke en eksakt dag."
		}
		view.Sources = append(view.Sources, lobbySourceView{
			ID: source.ID, PartyName: source.PartyName, RegisterName: source.RegisterName,
			LandingURL: source.LandingURL, CSVURL: source.CSVURL, Records: source.Records,
			Coverage: coverage, Precision: precision,
		})
		view.Parties = append(view.Parties, lobbyPartyFilter{ID: source.PartyID, Name: source.PartyName, Active: source.PartyID == party})
	}
	yearSet := map[int]bool{}
	for _, meeting := range index.Meetings {
		yearSet[meeting.Year] = true
	}
	var years []int
	for value := range yearSet {
		years = append(years, value)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(years)))
	for _, value := range years {
		asText := strconv.Itoa(value)
		view.Years = append(view.Years, lobbyYearFilter{Value: asText, Active: asText == year})
	}

	var matching []data.LobbyMeeting
	for _, meeting := range index.Meetings {
		if party != "" && meeting.PartyID != party {
			continue
		}
		if year != "" && strconv.Itoa(meeting.Year) != year {
			continue
		}
		if !lobbyMatches(meeting, sources[meeting.Source].PartyName, text) {
			continue
		}
		matching = append(matching, meeting)
	}
	sort.SliceStable(matching, func(i, j int) bool {
		a, b := lobbySortTime(matching[i]), lobbySortTime(matching[j])
		if !a.Equal(b) {
			return a.After(b)
		}
		return matching[i].ID < matching[j].ID
	})
	view.TotalMatches = len(matching)
	view.Pages = (len(matching) + lobbyPageSize - 1) / lobbyPageSize
	if view.Pages < 1 {
		view.Pages = 1
	}
	if view.Page > view.Pages {
		view.Page = view.Pages
	}
	view.From = (view.Page-1)*lobbyPageSize + 1
	end := view.Page * lobbyPageSize
	if end > len(matching) {
		end = len(matching)
	}
	view.To = end
	if len(matching) == 0 {
		view.From, view.To = 0, 0
		view.Summary = "Ingen møter passer til dette søket."
	} else {
		view.Summary = fmt.Sprintf("Viser %s–%s av %s møter.", thousands(view.From), thousands(view.To), thousands(view.TotalMatches))
	}
	view.PageLabel = fmt.Sprintf("Side %d av %d", view.Page, view.Pages)
	if view.Page > 1 {
		view.PreviousHref = lobbyPageHref(text, party, year, view.Page-1)
	}
	if view.Page < view.Pages {
		view.NextHref = lobbyPageHref(text, party, year, view.Page+1)
	}
	if len(matching) > 0 {
		for _, meeting := range matching[view.From-1 : end] {
			source := sources[meeting.Source]
			externalLabel, externalText := "Deltakere", meeting.Participants
			if source.DatePrecision == "week" {
				externalLabel = "Organisasjon"
				externalText = meeting.Organisation
			}
			if externalText == "" {
				externalText = "Ikke oppgitt"
			}
			partyPeople := meeting.PartyParticipants
			if partyPeople == "" {
				partyPeople = "Ikke oppgitt"
			}
			partyPeopleLabel := "Fra " + source.PartyName
			if source.DatePrecision == "week" {
				partyPeopleLabel = "Med (slik MDG har registrert det)"
			}
			topic := meeting.Topic
			if topic == "" {
				topic = "Tema ikke oppgitt"
			}
			view.Meetings = append(view.Meetings, lobbyMeetingView{
				ID: meeting.ID, PartyID: meeting.PartyID, PartyName: source.PartyName,
				DateLabel: meeting.DateLabel, Topic: topic,
				ExternalLabel: externalLabel, ExternalText: externalText,
				PartyParticipantsLabel: partyPeopleLabel, PartyParticipants: partyPeople,
				SourceURL: source.LandingURL, SourceName: source.RegisterName,
			})
		}
	}
	return view
}

// lobbyMatches uses AND between words.
func lobbyMatches(meeting data.LobbyMeeting, partyName, query string) bool {
	if query == "" {
		return true
	}
	haystack := strings.ToLower(strings.Join([]string{
		partyName, meeting.PartyID, strconv.Itoa(meeting.Year), meeting.DateLabel,
		meeting.Organisation, meeting.Topic, meeting.Participants, meeting.PartyParticipants,
	}, " "))
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(haystack, word) {
			return false
		}
	}
	return true
}

// lobbySortTime is used only for ordering. MDG's week becomes the Monday of that
// ISO week for comparison with Rødt's exact dates. It is never rendered as a date.
func lobbySortTime(meeting data.LobbyMeeting) time.Time {
	if meeting.Date != "" {
		parsed, err := time.Parse("2006-01-02", meeting.Date)
		if err == nil {
			return parsed
		}
	}
	jan4 := time.Date(meeting.Year, time.January, 4, 0, 0, 0, 0, time.UTC)
	daysFromMonday := (int(jan4.Weekday()) - int(time.Monday) + 7) % 7
	monday := jan4.AddDate(0, 0, -daysFromMonday)
	return monday.AddDate(0, 0, (meeting.Week-1)*7)
}

func lobbyPageHref(query, party, year string, page int) string {
	values := url.Values{}
	if query != "" {
		values.Set("q", query)
	}
	if party != "" {
		values.Set("parti", party)
	}
	if year != "" {
		values.Set("aar", year)
	}
	if page > 1 {
		values.Set("side", strconv.Itoa(page))
	}
	href := "/lobby"
	if len(values) > 0 {
		href += "?" + values.Encode()
	}
	return href + "#moter"
}
