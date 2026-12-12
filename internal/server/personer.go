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
}

type personRow struct {
	ID             string
	Name           string
	DisplayName    string
	County         string
	Party          string
	PartyID        string
	PartyShort     string
	Roles          []personRoleView
	VervCount      int
	InterestCount  int
	ProposalsCount int
	QuestionsCount int
	QuestionsText  string
	HasGovernment  bool
	// VoteText is one sentence about how this person actually voted, or empty
	// when the source published no per-representative rows for them. It is built
	// in Go rather than in the template so the wording sits next to the numbers
	// it describes and can be tested.
	VoteText string
	// CommitteeText names the committees this person sits on now. The source is a
	// snapshot with no dates, so the wording never implies when the seat began.
	CommitteeText string
}

type personHighlightItem struct {
	ID         string
	Name       string
	PartyID    string
	PartyShort string
	Metric     string
}

type partyCount struct {
	ID    string
	Party string
	Short string
	Count int
}

type endedRole struct {
	PersonID   string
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
	// Factual discovery highlights above the full representative table.
	CommitteeChairs []personHighlightItem
	TopDeviations   []personHighlightItem
	TopVerv         []personHighlightItem
	TopQuestions    []personHighlightItem
	QuestionSession string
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
	repByID := make(map[string]data.Representative, len(data.Representatives()))
	for _, r := range data.Representatives() {
		repByID[r.ID] = r
	}

	type devEntry struct {
		item      personHighlightItem
		deviation int
		voted     int
	}
	type vervEntry struct {
		item  personHighlightItem
		total int
		verv  int
	}
	type qEntry struct {
		item  personHighlightItem
		count int
	}
	type chairEntry struct {
		item      personHighlightItem
		committee string
	}

	var rows []personRow
	var chairs []chairEntry
	var devs []devEntry
	var vervs []vervEntry
	var qs []qEntry
	personIDByNameParty := map[string]string{}

	partyTally := map[string]int{}
	withVerv, withGov, roleTotal := 0, 0, 0

	for _, p := range data.People() {
		party := byID[p.PartyID]
		rep := repByID[p.ID]
		displayName := formatPersonDisplayName(p.Name)
		if rep.FirstName != "" && rep.LastName != "" {
			displayName = rep.FirstName + " " + rep.LastName
		}
		personIDByNameParty[p.Name+"|"+p.PartyID] = p.ID

		seats := data.CommitteesForPerson(p.ID)
		for _, seat := range seats {
			if seat.Role == "Leder" {
				chairs = append(chairs, chairEntry{
					committee: seat.CommitteeName,
					item: personHighlightItem{
						ID:         p.ID,
						Name:       displayName,
						PartyID:    p.PartyID,
						PartyShort: party.Short,
						Metric:     seat.CommitteeName,
					},
				})
			}
		}

		voteText := ""
		if v, ok := data.PersonVotesFor(p.ID); ok && v.Voted > 0 {
			voteText = voteSentence(v.Voted, v.Divisions, v.Deviation)
			if v.Deviation > 0 {
				devs = append(devs, devEntry{
					deviation: v.Deviation,
					voted:     v.Voted,
					item: personHighlightItem{
						ID:         p.ID,
						Name:       displayName,
						PartyID:    p.PartyID,
						PartyShort: party.Short,
						Metric:     fmt.Sprintf("%s avvik (av %s stemmer)", thousands(v.Deviation), thousands(v.Voted)),
					},
				})
			}
		}

		propCount := len(data.ProposalsForPerson(p.ID))
		qCount := len(data.QuestionsForPerson(p.ID))
		if qCount > 0 {
			qs = append(qs, qEntry{
				count: qCount,
				item: personHighlightItem{
					ID:         p.ID,
					Name:       displayName,
					PartyID:    p.PartyID,
					PartyShort: party.Short,
					Metric:     fmt.Sprintf("%d spørsmål", qCount),
				},
			})
		}

		row := personRow{
			VoteText:       voteText,
			CommitteeText:  committeeSentence(seats),
			ID:             p.ID,
			Name:           p.Name,
			DisplayName:    displayName,
			County:         rep.County,
			Party:          party.Name,
			PartyID:        p.PartyID,
			PartyShort:     party.Short,
			ProposalsCount: propCount,
			QuestionsCount: qCount,
			QuestionsText:  pluralNO(qCount, "skriftlig spørsmål", "skriftlige spørsmål"),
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
			}
			row.Roles = append(row.Roles, rv)
			if r.Role == "verv" {
				row.VervCount++
			}
			if r.Role == "selskapsinteresse" {
				row.InterestCount++
			}
			if r.Role == "statsrad" || r.Role == "statssekretar" {
				row.HasGovernment = true
			}
			roleTotal++
		}
		if row.VervCount > 0 {
			withVerv++
		}
		if totalReg := row.VervCount + row.InterestCount; totalReg > 0 {
			metric := pluralNO(totalReg, "oppføring", "oppføringer")
			if row.InterestCount > 0 {
				metric += fmt.Sprintf(" (%s, %s)",
					pluralNO(row.VervCount, "verv", "verv"),
					pluralNO(row.InterestCount, "selskapsinteresse", "selskapsinteresser"))
			}
			vervs = append(vervs, vervEntry{
				total: totalReg,
				verv:  row.VervCount,
				item: personHighlightItem{
					ID:         p.ID,
					Name:       displayName,
					PartyID:    p.PartyID,
					PartyShort: party.Short,
					Metric:     metric,
				},
			})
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

	sort.SliceStable(chairs, func(i, j int) bool {
		if chairs[i].committee != chairs[j].committee {
			return chairs[i].committee < chairs[j].committee
		}
		return chairs[i].item.ID < chairs[j].item.ID
	})
	committeeChairs := make([]personHighlightItem, 0, len(chairs))
	for _, c := range chairs {
		committeeChairs = append(committeeChairs, c.item)
	}

	sort.SliceStable(devs, func(i, j int) bool {
		if devs[i].deviation != devs[j].deviation {
			return devs[i].deviation > devs[j].deviation
		}
		if devs[i].voted != devs[j].voted {
			return devs[i].voted > devs[j].voted
		}
		return devs[i].item.ID < devs[j].item.ID
	})
	const topN = 5
	topDevs := make([]personHighlightItem, 0, topN)
	for i := 0; i < len(devs) && i < topN; i++ {
		topDevs = append(topDevs, devs[i].item)
	}

	sort.SliceStable(vervs, func(i, j int) bool {
		if vervs[i].total != vervs[j].total {
			return vervs[i].total > vervs[j].total
		}
		if vervs[i].verv != vervs[j].verv {
			return vervs[i].verv > vervs[j].verv
		}
		return vervs[i].item.ID < vervs[j].item.ID
	})
	topVerv := make([]personHighlightItem, 0, topN)
	for i := 0; i < len(vervs) && i < topN; i++ {
		topVerv = append(topVerv, vervs[i].item)
	}

	sort.SliceStable(qs, func(i, j int) bool {
		if qs[i].count != qs[j].count {
			return qs[i].count > qs[j].count
		}
		return qs[i].item.ID < qs[j].item.ID
	})
	topQuestions := make([]personHighlightItem, 0, topN)
	for i := 0; i < len(qs) && i < topN; i++ {
		topQuestions = append(topQuestions, qs[i].item)
	}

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
	var ended []endedRole
	for _, c := range hist.Ended {
		id := registerPartyCodeToID[c.Party]
		ended = append(ended, endedRole{
			PersonID:   personIDByNameParty[c.Name+"|"+id],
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
		CommitteeChairs:   committeeChairs,
		TopDeviations:     topDevs,
		TopVerv:           topVerv,
		TopQuestions:      topQuestions,
		QuestionSession:   data.QuestionsSummary().Source.Session,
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
		strings.Contains(strings.ToLower(p.DisplayName), qLower) ||
		strings.Contains(strings.ToLower(p.County), qLower) ||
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
