package server

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// The person view. Every field is read from internal/data/content/people/, which
// is written by tools/autopilot/lobby/promote_people.py only after the privacy
// gate and an adversarial verifier pass. Nothing here is computed from the
// evidence set: a role is a public-office fact, not a position.
//
// Two rules the page must keep:
//   - A verv date that is the register's snapshot is not a role start. It is
//     rendered as "registrert <dato>" and never as "fra".
//   - A role with no end date is "ikke avsluttet i registeret", not "sitter nå":
//     the register is a snapshot, so silence about an end is not proof of one.

type personRoleView struct {
	Label        string
	Organisation string
	Post         string
	From         string
	To           string
	Open         bool
	OpenLabel    string
	Snapshot     bool
	SourceURL    string
	SourceNote   string
}

type personRow struct {
	ID            string
	Name          string
	Party         string
	PartyID       string
	PartyShort    string
	Roles         []personRoleView
	VervCount     int
	HasGovernment bool
	// VoteText is one sentence about how this person actually voted, or empty
	// when the source published no per-representative rows for them. It is built
	// in Go rather than in the template so the wording sits next to the numbers
	// it describes and can be tested.
	VoteText string
	// CommitteeText names the committees this person sits on now. The source is a
	// snapshot with no dates, so the wording never implies when the seat began.
	CommitteeText string
}

type partyCount struct {
	ID    string
	Party string
	Short string
	Count int
}

type endedRole struct {
	Party      string
	PartyID    string
	PartyShort string
	Name       string
	Text       string
	Seen       string
	GoneBy     string
}

type personerView struct {
	Meta           pageMeta
	SnapshotDate   string
	People         []personRow
	Parties        []partyCount
	Total          int
	ShownCount     int
	Query          string
	SelectedParty  string
	Filtered       bool
	WithVerv       int
	WithGovernment int
	RoleTotal      int
	RegisterDate   string
	History        []endedRole
	HistoryFrom    string
	HistoryTo      string
	HistoryEnded   int
	HistoryNew     int
	HistoryPeople  int
	// VoteCoverage states how much of the vote record is per-person, so a reader
	// can weigh a person's number against what the source actually publishes.
	VoteCoverage string
	// CommitteeCoverage states what the committee pages cover and which bodies
	// they do not publish at all.
	CommitteeCoverage string
}

var roleLabels = map[string]string{
	"stortingsrepresentant": "Stortingsrepresentant",
	"verv":                  "Verv",
	"statsrad":              "Statsråd",
	"statssekretar":         "Statssekretær",
	"selskapsinteresse":     "Selskapsinteresse",
	"styrerverv":            "Styreverv",
	"daglig_leder":          "Daglig leder",
	"verv_i_organisasjon":   "Verv i organisasjon",
	"hoyringsdeltaker":      "Høringsdeltaker",
}

func roleLabel(role string) string {
	if l, ok := roleLabels[role]; ok {
		return l
	}
	return strings.ReplaceAll(role, "_", " ")
}

func buildPersonerView(ds *data.Dataset, snapshotDate string) personerView {
	byID := make(map[string]data.Party, len(ds.Parties))
	for _, p := range ds.Parties {
		byID[p.ID] = p
	}

	var rows []personRow
	partyTally := map[string]int{}
	withVerv, withGov, roleTotal := 0, 0, 0

	for _, p := range data.People() {
		party := byID[p.PartyID]
		voteText := ""
		if v, ok := data.PersonVotesFor(p.ID); ok && v.Voted > 0 {
			voteText = voteSentence(v.Voted, v.Divisions, v.Deviation)
		}
		row := personRow{
			VoteText:      voteText,
			CommitteeText: committeeSentence(data.CommitteesForPerson(p.ID)),
			ID:            p.ID,
			Name:          p.Name,
			Party:         party.Name,
			PartyID:       p.PartyID,
			PartyShort:    party.Short,
		}
		for _, r := range p.Roles {
			openLabel := "ikke avsluttet i registeret"
			if r.Role == "stortingsrepresentant" {
				// A seat is not a register entry: an empty end means the person
				// sits now, not that the register went quiet.
				openLabel = "sitter"
			}
			rv := personRoleView{
				Label:        roleLabel(r.Role),
				Organisation: r.Organisation,
				Post:         r.Post,
				From:         r.From,
				To:           r.To,
				Open:         r.Holding(),
				OpenLabel:    openLabel,
				Snapshot:     r.SnapshotDated(),
				SourceURL:    r.SourceURL,
				SourceNote:   r.SourceNote,
			}
			row.Roles = append(row.Roles, rv)
			if r.Role == "verv" {
				row.VervCount++
			}
			if r.Role == "statsrad" || r.Role == "statssekretar" {
				row.HasGovernment = true
			}
			roleTotal++
		}
		if row.VervCount > 0 {
			withVerv++
		}
		if row.HasGovernment {
			withGov++
		}
		partyTally[p.PartyID]++
		rows = append(rows, row)
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Party != rows[j].Party {
			return rows[i].Party < rows[j].Party
		}
		return rows[i].Name < rows[j].Name
	})

	var parties []partyCount
	for id, n := range partyTally {
		parties = append(parties, partyCount{
			ID:    id,
			Party: byID[id].Name,
			Short: byID[id].Short,
			Count: n,
		})
	}
	// Count descending, then name ascending. Without the tie-breaker the order of
	// equal counts came from the map iteration and changed on every request.
	sort.SliceStable(parties, func(i, j int) bool {
		if parties[i].Count != parties[j].Count {
			return parties[i].Count > parties[j].Count
		}
		return parties[i].Party < parties[j].Party
	})

	hist := data.RegisterHistoryDiff()
	apiToID := map[string]string{"A": "ap", "FrP": "frp", "H": "h", "SV": "sv", "Sp": "sp",
		"R": "rodt", "MDG": "mdg", "KrF": "krf", "V": "v"}
	var ended []endedRole
	for _, c := range hist.Ended {
		id := apiToID[c.Party]
		ended = append(ended, endedRole{
			Party:      byID[id].Name,
			PartyID:    id,
			PartyShort: byID[id].Short,
			Name:       c.Name,
			Text:       c.Text,
			Seen:       c.Seen,
			GoneBy:     c.GoneBy,
		})
	}
	from, to := "", ""
	if len(hist.ComparedBetween) == 2 {
		from, to = hist.ComparedBetween[0], hist.ComparedBetween[1]
	}

	return personerView{
		Meta: meta("Personer · verv og offentlige roller",
			"Hvem som sitter i hvilke verv: stortingsrepresentanter med daterte roller fra Stortingets vervregister og regjeringsapparatet. Hver rolle har en kilde.",
			"/personer"),
		SnapshotDate:      snapshotDate,
		People:            rows,
		Parties:           parties,
		Total:             len(rows),
		ShownCount:        len(rows),
		WithVerv:          withVerv,
		WithGovernment:    withGov,
		RoleTotal:         roleTotal,
		RegisterDate:      data.VervSnapshotDate(),
		History:           ended,
		HistoryFrom:       from,
		HistoryTo:         to,
		HistoryEnded:      hist.Counts.RolesEnded,
		HistoryNew:        hist.Counts.RolesNew,
		HistoryPeople:     hist.Counts.PeopleInBoth,
		VoteCoverage:      voteCoverage(),
		CommitteeCoverage: committeeCoverage(),
	}
}

// filterPersonerView narrows view.People by an optional free-text query (matched
// case-insensitively against name, party, committee, role label/post, and
// organisation) and an optional party ID, leaving Total and Parties untouched.
func filterPersonerView(view personerView, rawQuery, rawParty string) personerView {
	q := strings.TrimSpace(rawQuery)
	parti := strings.ToLower(strings.TrimSpace(rawParty))
	view.Query = q
	view.SelectedParty = parti
	view.Filtered = q != "" || parti != ""
	if !view.Filtered {
		view.ShownCount = len(view.People)
		return view
	}

	qLower := strings.ToLower(q)
	matched := make([]personRow, 0, len(view.People))
	for _, p := range view.People {
		if parti != "" && p.PartyID != parti {
			continue
		}
		if qLower != "" && !personMatchesQuery(p, qLower) {
			continue
		}
		matched = append(matched, p)
	}
	view.People = matched
	view.ShownCount = len(matched)
	return view
}

func personMatchesQuery(p personRow, qLower string) bool {
	if strings.Contains(strings.ToLower(p.Name), qLower) ||
		strings.Contains(strings.ToLower(p.Party), qLower) ||
		strings.Contains(strings.ToLower(p.PartyShort), qLower) ||
		strings.Contains(strings.ToLower(p.CommitteeText), qLower) {
		return true
	}
	for _, r := range p.Roles {
		if strings.Contains(strings.ToLower(r.Label), qLower) ||
			strings.Contains(strings.ToLower(r.Post), qLower) ||
			strings.Contains(strings.ToLower(r.Organisation), qLower) {
			return true
		}
	}
	return false
}

// voteSentence states what a reader can actually conclude: how often the person
// voted in divisions where the source names every representative, and how often
// that vote differed from their own party's line. Absences are not mentioned
// because a missing row and an absent member look the same from here.
func voteSentence(voted, divisions, deviation int) string {
	s := fmt.Sprintf("Stemte i %s av %s divisjoner der Stortinget førte navn.",
		thousands(voted), thousands(divisions))
	if deviation == 0 {
		return s + " Aldri mot eget partis linje."
	}
	ord := "ganger"
	if deviation == 1 {
		ord = "gang"
	}
	return fmt.Sprintf("%s %s %s mot eget partis linje.", s, thousands(deviation), ord)
}

// committeeSentence names a person's committee seats. The role is shown only when
// it is more than "Medlem", so a leader is visible and an ordinary seat is not
// padded with a word that adds nothing.
func committeeSentence(seats []data.CommitteeSeat) string {
	if len(seats) == 0 {
		return ""
	}
	parts := make([]string, 0, len(seats))
	for _, s := range seats {
		switch s.Role {
		case "Leder":
			parts = append(parts, s.CommitteeName+" (leder)")
		case "Første nestleder":
			parts = append(parts, s.CommitteeName+" (første nestleder)")
		case "Nestleder":
			parts = append(parts, s.CommitteeName+" (nestleder)")
		default:
			parts = append(parts, s.CommitteeName)
		}
	}
	return "Komité: " + strings.Join(parts, ", ") + "."
}

// isoDatePrefix returns the YYYY-MM-DD prefix of an ISO timestamp, or s
// unchanged when shorter than 10 bytes.
func isoDatePrefix(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

// committeeCoverage states the artefact's reach, including the bodies the source
// publishes no member list for. Naming them is the point: silence would read as
// "nobody sits there".
func committeeCoverage() string {
	return formatCommitteeCoverage(data.CommitteeSummary())
}

func formatCommitteeCoverage(ci data.CommitteeIndex) string {
	if len(ci.Committees) == 0 {
		return ""
	}
	text := fmt.Sprintf("Komitémedlemskap er hentet fra Stortingets komitésider %s: %d komiteer, %d medlemskap. Sidene oppgir ingen start- eller sluttdato, så dette er et øyeblikksbilde, ikke en datert rolle.",
		isoDatePrefix(ci.GeneratedAt), len(ci.Committees), ci.Counts["memberships"])
	if len(ci.Unpublished) > 0 {
		names := make([]string, 0, len(ci.Unpublished))
		for _, u := range ci.Unpublished {
			names = append(names, u["name"])
		}
		sort.Strings(names)
		text += " Uten publisert medlemsliste: " + strings.Join(names, ", ") + "."
	}
	return text
}

// voteCoverage reports how much of the division record is per-person, so nobody
// reads one person's number as if it covered every division the Storting held.
func voteCoverage() string {
	return formatVoteCoverage(data.PersonVoteSummary())
}

func formatVoteCoverage(pv data.PersonVotes) string {
	if pv.DivisionsWithRows == 0 {
		return ""
	}
	return fmt.Sprintf("Navngitte stemmer: %s av %s divisjoner, %s rader. Personopplysningene er bygget %s.",
		thousands(pv.DivisionsWithRows), thousands(pv.DivisionsChecked),
		thousands(pv.RepresentativeRows), isoDatePrefix(pv.GeneratedAt))
}
