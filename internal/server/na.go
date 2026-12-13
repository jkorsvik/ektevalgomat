package server

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

type naPartyVoteChip struct {
	ID    string
	Short string
	Name  string
}

type naVoteItem struct {
	VoteringID   int
	Date         string
	DateNO       string
	Title        string
	Forslag      string
	SakID        string
	SakURL       string
	ForCount     int
	MotCount     int
	SplitCount   int
	AbsentCount  int
	ForParties   []naPartyVoteChip
	MotParties   []naPartyVoteChip
	SplitParties []naPartyVoteChip
}

type naDeviationItem struct {
	PersonID       string
	DisplayName    string
	HasDossier     bool
	PartyID        string
	PartyShort     string
	PartyName      string
	Date           string
	DateNO         string
	VoteLabel      string
	PartyLineLabel string
	Forslag        string
	SakID          string
	SakURL         string
}

type naProposerChip struct {
	ID         string
	Name       string
	PartyShort string
	HasDossier bool
}

type naProposalItem struct {
	ID        string
	Date      string
	DateNO    string
	Reference string
	Title     string
	Committee string
	URL       string
	Proposers []naProposerChip
}

type naQuestionItem struct {
	ID              string
	Number          int
	Date            string
	DateNO          string
	PersonID        string
	PersonName      string
	HasDossier      bool
	PartyID         string
	PartyShort      string
	ToMinisterTitle string
	Title           string
	URL             string
}

type naAuditItem struct {
	Published    string
	PublishedNO  string
	Title        string
	Categories   string
	URL          string
	SourceLabel  string
	IsStortinget bool
}

type naVervChangeItem struct {
	Kind       string
	PersonID   string
	Name       string
	PartyID    string
	PartyShort string
	Text       string
	Timing     string
}

type naView struct {
	Meta         pageMeta
	SnapshotDate string
	RegisterDate string
	Session      string

	NonUnanimousCount int
	VotesShown        int
	Votes             []naVoteItem

	DeviationTotal   int
	DeviationMPCount int
	DeviationMPText  string
	DeviationsShown  int
	Deviations       []naDeviationItem

	ProposalSessionTotal int
	ProposalsShown       int
	Proposals            []naProposalItem

	QuestionTotal  int
	QuestionsShown int
	Questions      []naQuestionItem

	AuditTotal         int
	AuditRRCount       int
	AuditRRText        string
	AuditStortingCount int
	AuditStortingText  string
	Audits             []naAuditItem

	HistoryFrom         string
	HistoryTo           string
	HistoryPeople       int
	HistoryPeopleText   string
	HistoryNewCount     int
	HistoryNewText      string
	HistoryEndedCount   int
	HistoryEndedText    string
	HistoryCarriedCount int
	HistoryCarriedText  string
	HistoryNew          []naVervChangeItem
	HistoryEnded        []naVervChangeItem
}

func committeeNameMap() map[string]string {
	m := map[string]string{}
	for _, c := range data.Committees() {
		if c.ID != "" && c.Name != "" {
			m[c.ID] = c.Name
		}
	}
	for _, r := range data.CommitteeRosters() {
		if r.ID != "" && r.Name != "" {
			if _, ok := m[r.ID]; !ok {
				m[r.ID] = r.Name
			}
		}
	}
	for _, cs := range data.CommitteeHearingStats() {
		if cs.KomiteID != "" && cs.Komite != "" {
			if _, ok := m[cs.KomiteID]; !ok {
				m[cs.KomiteID] = cs.Komite
			}
		}
	}
	return m
}

func buildNaView(ds *data.Dataset, snapshotDate string) naView {
	const (
		currentSession = "2026-2027"
		maxVotes       = 25
		maxDeviations  = 20
		maxProposals   = 15
		maxQuestions   = 15
	)

	partyByID := make(map[string]data.Party, len(ds.Parties))
	for _, p := range ds.Parties {
		partyByID[p.ID] = p
	}

	peopleByID := make(map[string]data.Person, len(data.People()))
	personDisplayByID := make(map[string]string, len(data.People()))
	personIDByNameParty := make(map[string]string, len(data.People()))
	repByID := make(map[string]data.Representative, len(data.Representatives()))
	for _, r := range data.Representatives() {
		repByID[r.ID] = r
	}
	for _, p := range data.People() {
		peopleByID[p.ID] = p
		personIDByNameParty[p.Name+"|"+p.PartyID] = p.ID
		disp := formatPersonDisplayName(p.Name)
		if rep, ok := repByID[p.ID]; ok && rep.FirstName != "" && rep.LastName != "" {
			disp = rep.FirstName + " " + rep.LastName
		}
		personDisplayByID[p.ID] = disp
	}

	// 1. Newest 25 non-unanimous 2026-2027 votes.
	var sessionVotes []data.Vote
	for _, v := range data.Votes() {
		if !v.Unanimous && v.Session == currentSession {
			sessionVotes = append(sessionVotes, v)
		}
	}
	sort.Slice(sessionVotes, func(i, j int) bool {
		if sessionVotes[i].Date != sessionVotes[j].Date {
			return sessionVotes[i].Date > sessionVotes[j].Date
		}
		return sessionVotes[i].VoteringID > sessionVotes[j].VoteringID
	})
	limitVotes := len(sessionVotes)
	if limitVotes > maxVotes {
		limitVotes = maxVotes
	}
	voteItems := make([]naVoteItem, 0, limitVotes)
	for _, v := range sessionVotes[:limitVotes] {
		forslag := cleanProposalText(v.Forslag)
		title := strings.TrimSpace(v.SakTitle)
		if title == "" {
			title = forslag
		}
		forslagSummary := trimTo(forslag, 260)
		if forslagSummary == title {
			forslagSummary = ""
		}
		sakURL := ""
		if v.SakID != "" {
			sakURL = "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + url.QueryEscape(v.SakID)
		}
		item := naVoteItem{
			VoteringID: v.VoteringID,
			Date:       v.Date,
			DateNO:     dateNO(v.Date),
			Title:      title,
			Forslag:    forslagSummary,
			SakID:      v.SakID,
			SakURL:     sakURL,
		}
		for _, p := range ds.Parties {
			chip := naPartyVoteChip{ID: p.ID, Short: p.Short, Name: p.Name}
			switch v.Parties[p.ID] {
			case "for":
				item.ForCount++
				item.ForParties = append(item.ForParties, chip)
			case "mot":
				item.MotCount++
				item.MotParties = append(item.MotParties, chip)
			case "split":
				item.SplitCount++
				item.SplitParties = append(item.SplitParties, chip)
			case "absent":
				item.AbsentCount++
			}
		}
		voteItems = append(voteItems, item)
	}

	// 2. Party-line deviations across all recorded MPs/substitutes in 2026-2027.
	type rawDev struct {
		personID   string
		name       string
		hasDossier bool
		partyID    string
		dev        data.PersonVoteDeviation
	}
	var allDevs []rawDev
	devMPs := map[string]bool{}
	pvSummary := data.PersonVoteSummary()
	for pid, pv := range pvSummary.Persons {
		if len(pv.RecentDeviations) == 0 {
			continue
		}
		_, hasDossier := peopleByID[pid]
		disp := pv.Name
		if hasDossier && personDisplayByID[pid] != "" {
			disp = personDisplayByID[pid]
		}
		partyID := pv.Party
		if hasDossier && peopleByID[pid].PartyID != "" {
			partyID = peopleByID[pid].PartyID
		}
		for _, d := range pv.RecentDeviations {
			allDevs = append(allDevs, rawDev{
				personID:   pid,
				name:       disp,
				hasDossier: hasDossier,
				partyID:    partyID,
				dev:        d,
			})
			devMPs[pid] = true
		}
	}
	sort.Slice(allDevs, func(i, j int) bool {
		if allDevs[i].dev.Date != allDevs[j].dev.Date {
			return allDevs[i].dev.Date > allDevs[j].dev.Date
		}
		if allDevs[i].dev.VoteringID != allDevs[j].dev.VoteringID {
			return allDevs[i].dev.VoteringID > allDevs[j].dev.VoteringID
		}
		return allDevs[i].personID < allDevs[j].personID
	})
	limitDevs := len(allDevs)
	if limitDevs > maxDeviations {
		limitDevs = maxDeviations
	}
	devItems := make([]naDeviationItem, 0, limitDevs)
	for _, rd := range allDevs[:limitDevs] {
		party := partyByID[rd.partyID]
		sakURL := ""
		if rd.dev.SakID != "" {
			sakURL = "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + url.QueryEscape(rd.dev.SakID)
		}
		devItems = append(devItems, naDeviationItem{
			PersonID:       rd.personID,
			DisplayName:    rd.name,
			HasDossier:     rd.hasDossier,
			PartyID:        rd.partyID,
			PartyShort:     party.Short,
			PartyName:      party.Name,
			Date:           rd.dev.Date,
			DateNO:         dateNO(rd.dev.Date),
			VoteLabel:      "Stemte " + rd.dev.Vote,
			PartyLineLabel: "Partilinje " + rd.dev.PartyLine,
			Forslag:        trimTo(cleanProposalText(rd.dev.Forslag), 220),
			SakID:          rd.dev.SakID,
			SakURL:         sakURL,
		})
	}

	// 3a. Newest 15 Dokument 8 / 2026-2027 proposals.
	rawProps := data.ProposalsForSession(currentSession)
	limitProps := len(rawProps)
	if limitProps > maxProposals {
		limitProps = maxProposals
	}
	propItems := make([]naProposalItem, 0, limitProps)
	for _, pr := range rawProps[:limitProps] {
		proposers := make([]naProposerChip, 0, len(pr.Proposers))
		for _, m := range pr.Proposers {
			_, hasDossier := peopleByID[m.ID]
			pShort := m.PartyName
			if m.PartyID != "" {
				pShort = partyShortLabel(ds, m.PartyID)
			}
			proposers = append(proposers, naProposerChip{
				ID:         m.ID,
				Name:       m.Name,
				PartyShort: pShort,
				HasDossier: hasDossier,
			})
		}
		propItems = append(propItems, naProposalItem{
			ID:        pr.ID,
			Date:      pr.UpdatedAt,
			DateNO:    dateNO(pr.UpdatedAt),
			Reference: pr.Reference,
			Title:     pr.Title,
			Committee: pr.Committee,
			URL:       "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + url.QueryEscape(pr.ID),
			Proposers: proposers,
		})
	}

	// 3b. Newest 15 written questions (2026-2027).
	qsIndex := data.QuestionsSummary()
	rawQs := append([]data.WrittenQuestion(nil), qsIndex.Questions...)
	sort.SliceStable(rawQs, func(i, j int) bool {
		if rawQs[i].Date != rawQs[j].Date {
			return rawQs[i].Date > rawQs[j].Date
		}
		if rawQs[i].Number != rawQs[j].Number {
			return rawQs[i].Number > rawQs[j].Number
		}
		return rawQs[i].ID > rawQs[j].ID
	})
	limitQs := len(rawQs)
	if limitQs > maxQuestions {
		limitQs = maxQuestions
	}
	qItems := make([]naQuestionItem, 0, limitQs)
	for _, q := range rawQs[:limitQs] {
		_, hasDossier := peopleByID[q.PersonID]
		pName := q.PersonName
		if disp, ok := personDisplayByID[q.PersonID]; ok && disp != "" {
			pName = disp
		}
		qItems = append(qItems, naQuestionItem{
			ID:              q.ID,
			Number:          q.Number,
			Date:            q.Date,
			DateNO:          dateNO(q.Date),
			PersonID:        q.PersonID,
			PersonName:      pName,
			HasDossier:      hasDossier,
			PartyID:         q.PartyID,
			PartyShort:      partyShortLabel(ds, q.PartyID),
			ToMinisterTitle: q.ToMinisterTitle,
			Title:           q.Title,
			URL:             q.URL,
		})
	}

	// 4. Riksrevisjonen audit reports (separating riksrevisjonen.no vs Stortinget Dokument 3).
	rawAudits := data.AuditReports()
	auditItems := make([]naAuditItem, 0, len(rawAudits))
	rrCount, stCount := 0, 0
	for _, a := range rawAudits {
		isSt := strings.Contains(a.URL, "stortinget.no")
		srcLabel := "riksrevisjonen.no"
		if isSt {
			srcLabel = "Stortinget (Dokument 3)"
			stCount++
		} else {
			rrCount++
		}
		auditItems = append(auditItems, naAuditItem{
			Published:    a.Published,
			PublishedNO:  dateNO(a.Published),
			Title:        a.Title,
			Categories:   strings.Join(a.Categories, ", "),
			URL:          a.URL,
			SourceLabel:  srcLabel,
			IsStortinget: isSt,
		})
	}

	// 5. Verv register history diff (2026-10-30..2026-12-12).
	hist := data.RegisterHistoryDiff()
	histFrom, histTo := "", ""
	if len(hist.ComparedBetween) == 2 {
		histFrom, histTo = hist.ComparedBetween[0], hist.ComparedBetween[1]
	}
	makeVervItem := func(kind string, c data.RegisterChange, timing string) naVervChangeItem {
		pid := registerPartyCodeToID[c.Party]
		pShort := c.Party
		if party, ok := partyByID[pid]; ok && party.Short != "" {
			pShort = party.Short
		}
		personID := personIDByNameParty[c.Name+"|"+pid]
		dispName := formatPersonDisplayName(c.Name)
		if personID != "" && personDisplayByID[personID] != "" {
			dispName = personDisplayByID[personID]
		}
		return naVervChangeItem{
			Kind:       kind,
			PersonID:   personID,
			Name:       dispName,
			PartyID:    pid,
			PartyShort: pShort,
			Text:       c.Text,
			Timing:     timing,
		}
	}
	var histNew, histEnded []naVervChangeItem
	for _, c := range hist.New {
		histNew = append(histNew, makeVervItem("Kommet til", c, "ny ved "+c.FirstSeen))
	}
	for _, c := range hist.Ended {
		histEnded = append(histEnded, makeVervItem("Borte mellom utgaver", c, "sett "+c.Seen+", borte innen "+c.GoneBy))
	}

	return withNaInflections(naView{
		Meta:                 naMeta(),
		SnapshotDate:         snapshotDate,
		RegisterDate:         data.VervSnapshotDate(),
		Session:              currentSession,
		NonUnanimousCount:    len(sessionVotes),
		VotesShown:           len(voteItems),
		Votes:                voteItems,
		DeviationTotal:       len(allDevs),
		DeviationMPCount:     len(devMPs),
		DeviationsShown:      len(devItems),
		Deviations:           devItems,
		ProposalSessionTotal: len(rawProps),
		ProposalsShown:       len(propItems),
		Proposals:            propItems,
		QuestionTotal:        qsIndex.Counts.Questions,
		QuestionsShown:       len(qItems),
		Questions:            qItems,
		AuditTotal:           len(auditItems),
		AuditRRCount:         rrCount,
		AuditStortingCount:   stCount,
		Audits:               auditItems,
		HistoryFrom:          histFrom,
		HistoryTo:            histTo,
		HistoryPeople:        hist.Counts.PeopleInBoth,
		HistoryNewCount:      hist.Counts.RolesNew,
		HistoryEndedCount:    hist.Counts.RolesEnded,
		HistoryCarriedCount:  hist.Counts.RolesCarried,
		HistoryNew:           histNew,
		HistoryEnded:         histEnded,
	})
}

func formatAuditRRCount(n int) string {
	if n == 1 {
		return "1 rapport"
	}
	if n == 0 {
		return "0 rapporter"
	}
	return fmt.Sprintf("%s siste rapporter", thousands(n))
}

func withNaInflections(v naView) naView {
	v.DeviationMPText = pluralNO(v.DeviationMPCount, "representant", "representanter")
	v.AuditRRText = formatAuditRRCount(v.AuditRRCount)
	v.AuditStortingText = pluralNO(v.AuditStortingCount, "Dokument 3-sak", "Dokument 3-saker")
	v.HistoryPeopleText = pluralNO(v.HistoryPeople, "person", "personer")
	v.HistoryNewText = pluralNO(v.HistoryNewCount, "ny oppføring", "nye oppføringer")
	v.HistoryEndedText = pluralNO(v.HistoryEndedCount, "oppføring", "oppføringer")
	v.HistoryCarriedText = pluralNO(v.HistoryCarriedCount, "uendret oppføring", "uendrede oppføringer")
	return v
}
