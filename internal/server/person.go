package server

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

type personGovBadge struct {
	Label  string
	Period string
	Active bool
}

type personHistoryItem struct {
	Text      string
	Seen      string
	GoneBy    string
	FirstSeen string
}

type personCommitteeOrgView struct {
	Organisation string
	Hearings     int
	Submissions  string
}

type personCommitteeView struct {
	CommitteeID   string
	CommitteeName string
	Role          string
	IsChair       bool
	TopOrgs       []personCommitteeOrgView
}

type personProposalView struct {
	ID            string
	Session       string
	Reference     string
	Title         string
	Committee     string
	Subjects      string
	ProposerCount int
	URL           string
}

type personDeviationView struct {
	VoteringID     int
	Date           string
	VoteLabel      string
	PartyLineLabel string
	Forslag        string
	SakID          string
	SakURL         string
}

type personCrossDonorParty struct {
	PartyID          string
	PartyShort       string
	TotalKr          string
	CentralKr        string
	RegionalLocalKr  string
	HasRegionalLocal bool
}

type personCrossMatchView struct {
	RoleLabel            string
	Post                 string
	OrgName              string
	MatchedDonor         bool
	DonorParties         []personCrossDonorParty
	TotalDonatedKr       string
	DonorYears           string
	MatchedHearing       bool
	HearingCount         int
	WrittenCount         int
	OralCount            int
	HearingSummaryText   string
	CommitteesText       string
	SharedCommitteesText string
	SameCommittee        bool
}

type personQuestionView struct {
	ID              string
	Number          int
	Date            string
	ToMinisterTitle string
	Title           string
	URL             string
}

type personEvidenceView struct {
	ID              string
	StatementNumber int
	StatementShort  string
	Date            string
	RawDate         string
	EvidenceType    string
	EvidenceClass   string
	SourceTier      string
	Actor           string
	ScanSummary     string
	VerbatimExcerpt string
	SourceName      string
	SourceURL       string
	StatementHref   string
}

type personDetailView struct {
	Meta         pageMeta
	SnapshotDate string
	RegisterDate string
	Session      string

	PersonID        string
	DisplayName     string
	RegisterName    string
	Party           data.Party
	County          string
	Deputy          bool
	SeatBadge       string
	GovernmentRoles []personGovBadge
	HasActiveGov    bool

	RoleCount      int
	VervCount      int
	InterestCount  int
	InterestText   string
	CommitteeCount int
	ProposalCount  int
	QuestionCount  int
	EvidenceCount  int
	VoteHeadline   string

	Roles             []personRoleView
	HistoryFrom       string
	HistoryTo         string
	HistoryEnded      []personHistoryItem
	HistoryNew        []personHistoryItem
	Committees        []personCommitteeView
	CommitteeCoverage string
	HearingSession    string
	HearingCoverage   string

	CrossMatches        []personCrossMatchView
	InfluenceDisclaimer string

	HasVotes                 bool
	VoteSentence             string
	VotedText                string
	DivisionsText            string
	ForText                  string
	MotText                  string
	DeviationText            string
	HistoricalDeviationCount int
	RecentDeviations         []personDeviationView
	SessionsText             string
	VoteCoverage             string

	ProposalSession       string
	ProposalSessionsText  string
	ProposalSessionsShort string
	Proposals             []personProposalView
	QuestionSession       string
	QuestionsVisible      []personQuestionView
	QuestionsExtra        []personQuestionView
	QuestionsExtraSummary string

	Evidence            []personEvidenceView
	TopDonors2025       []pengerCentralDonor
	ComparePartnerID    string
	ComparePartnerShort string
}

var registerPartyCodeToID = map[string]string{
	"A":   "ap",
	"FrP": "frp",
	"H":   "h",
	"SV":  "sv",
	"Sp":  "sp",
	"R":   "rodt",
	"MDG": "mdg",
	"KrF": "krf",
	"V":   "v",
}

type personStaticCache struct {
	repByID               map[string]data.Representative
	commNames             map[string]string
	topOrgsByCommittee    map[string][]personCommitteeOrgView
	crossMatchesByPerson  map[string][]data.PersonRegisterMatch
	historyFrom           string
	historyTo             string
	historyEndedByKey     map[string][]personHistoryItem
	historyNewByKey       map[string][]personHistoryItem
	hearingSession        string
	hearingCoverage       string
	committeeCoverage     string
	voteCoverage          string
	proposalSession       string
	proposalSessionsText  string
	proposalSessionsShort string
	proposalsByPerson     map[string][]personProposalView
	questionSession       string
	questionsByPerson     map[string][]personQuestionView
	topDonors2025ByParty  map[string][]data.RegisterDonor
}

var (
	personCacheOnce sync.Once
	personCache     personStaticCache
)

func initPersonCrossMatches() {
	personCacheOnce.Do(func() {
		ppl := data.People()
		reps := data.Representatives()
		repByID := make(map[string]data.Representative, len(reps))
		for _, r := range reps {
			repByID[r.ID] = r
		}

		commNames := committeeNameMap()
		rosters := data.CommitteeRosters()
		topOrgsByCommittee := make(map[string][]personCommitteeOrgView, len(rosters))
		for _, c := range rosters {
			rawOrgs := data.TopOrganisationsForCommittee(c.ID, 8)
			topOrgs := make([]personCommitteeOrgView, 0, len(rawOrgs))
			for _, o := range rawOrgs {
				topOrgs = append(topOrgs, personCommitteeOrgView{
					Organisation: o.Organisation,
					Hearings:     o.Hearings,
					Submissions:  thousands(o.Submissions),
				})
			}
			topOrgsByCommittee[c.ID] = topOrgs
		}

		allMatches := data.AllPersonCrossRegisterMatches()
		crossByPerson := make(map[string][]data.PersonRegisterMatch, len(allMatches))
		for _, m := range allMatches {
			crossByPerson[m.PersonID] = append(crossByPerson[m.PersonID], m)
		}

		hist := data.RegisterHistoryDiff()
		histFrom, histTo := "", ""
		if len(hist.ComparedBetween) == 2 {
			histFrom, histTo = hist.ComparedBetween[0], hist.ComparedBetween[1]
		}
		historyEndedByKey := make(map[string][]personHistoryItem, len(hist.Ended))
		for _, c := range hist.Ended {
			key := c.Name + "|" + registerPartyCodeToID[c.Party]
			historyEndedByKey[key] = append(historyEndedByKey[key], personHistoryItem{
				Text:   c.Text,
				Seen:   c.Seen,
				GoneBy: c.GoneBy,
			})
		}
		historyNewByKey := make(map[string][]personHistoryItem, len(hist.New))
		for _, c := range hist.New {
			key := c.Name + "|" + registerPartyCodeToID[c.Party]
			historyNewByKey[key] = append(historyNewByKey[key], personHistoryItem{
				Text:      c.Text,
				FirstSeen: c.FirstSeen,
			})
		}

		hs := data.HearingsSummary()
		hearingCov := fmt.Sprintf(
			"Høringsgrunnlag for sesjonen %s: %s totalt, %s med publiserte skriftlige innspill (%s fra %s). For %s returnerer Stortingets åpne data HTTP 500 uten innspillsliste. Bare organisasjonsnavn og dato lagres — fritekst fra innsendte notater tas aldri med.",
			hs.Session,
			pluralNO(hs.Hearings, "komitéhøring", "komitéhøringer"),
			thousands(hs.HearingsWithSubmissions),
			pluralNO(hs.Submissions, "innspill", "innspill"),
			pluralNO(hs.DistinctOrganisations, "ulik organisasjon", "ulike organisasjoner"),
			pluralNO(hs.HearingsHTTP500NoData, "høring", "høringer"),
		)

		propSessions := data.ProposalSessions()
		propSessionsShort := joinNorwegianList(propSessions)
		propSessionsText := "sesjonen " + data.ProposalSession()
		if len(propSessions) > 1 {
			propSessionsText = "sesjonene " + propSessionsShort
		} else if len(propSessions) == 1 {
			propSessionsText = "sesjonen " + propSessions[0]
		}

		proposalsByPerson := make(map[string][]personProposalView, len(ppl))
		questionsByPerson := make(map[string][]personQuestionView, len(ppl))
		for _, p := range ppl {
			rawProps := data.ProposalsForPerson(p.ID)
			if len(rawProps) > 0 {
				props := make([]personProposalView, 0, len(rawProps))
				for _, pr := range rawProps {
					props = append(props, personProposalView{
						ID:            pr.ID,
						Session:       pr.Session,
						Reference:     pr.Reference,
						Title:         pr.Title,
						Committee:     pr.Committee,
						Subjects:      strings.Join(pr.Subjects, ", "),
						ProposerCount: len(pr.Proposers),
						URL:           "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + url.QueryEscape(pr.ID),
					})
				}
				proposalsByPerson[p.ID] = props
			}
			rawQs := data.QuestionsForPerson(p.ID)
			if len(rawQs) > 0 {
				qs := make([]personQuestionView, 0, len(rawQs))
				for _, q := range rawQs {
					qs = append(qs, personQuestionView{
						ID:              q.ID,
						Number:          q.Number,
						Date:            dateNO(q.Date),
						ToMinisterTitle: q.ToMinisterTitle,
						Title:           q.Title,
						URL:             q.URL,
					})
				}
				questionsByPerson[p.ID] = qs
			}
		}

		topDonors2025ByParty := make(map[string][]data.RegisterDonor, len(data.Store.Parties))
		const topDonorLimit = 3
		for _, party := range data.Store.Parties {
			donors := data.RegisterCentralDonors(party.ID, "2025")
			if len(donors) > topDonorLimit {
				donors = donors[:topDonorLimit]
			}
			topDonors2025ByParty[party.ID] = append([]data.RegisterDonor(nil), donors...)
		}

		personCache = personStaticCache{
			repByID:               repByID,
			commNames:             commNames,
			topOrgsByCommittee:    topOrgsByCommittee,
			crossMatchesByPerson:  crossByPerson,
			historyFrom:           histFrom,
			historyTo:             histTo,
			historyEndedByKey:     historyEndedByKey,
			historyNewByKey:       historyNewByKey,
			hearingSession:        hs.Session,
			hearingCoverage:       hearingCov,
			committeeCoverage:     committeeCoverage(),
			voteCoverage:          voteCoverage(),
			proposalSession:       data.ProposalSession(),
			proposalSessionsText:  propSessionsText,
			proposalSessionsShort: propSessionsShort,
			proposalsByPerson:     proposalsByPerson,
			questionSession:       data.QuestionsSummary().Source.Session,
			questionsByPerson:     questionsByPerson,
			topDonors2025ByParty:  topDonors2025ByParty,
		}
	})
}

// personCrossMatches returns a safe copy of the precomputed cross-register
// matches for personID in the exact deterministic order of AllPersonCrossRegisterMatches.
func personCrossMatches(personID string) []data.PersonRegisterMatch {
	if personID == "" {
		return nil
	}
	initPersonCrossMatches()
	matches := personCache.crossMatchesByPerson[personID]
	if len(matches) == 0 {
		return nil
	}
	out := make([]data.PersonRegisterMatch, len(matches))
	copy(out, matches)
	return out
}

func lookupPerson(id string) (data.Person, bool) {
	if id == "" {
		return data.Person{}, false
	}
	if p, ok := data.PersonByID(id); ok {
		return p, true
	}
	upper := strings.ToUpper(id)
	if upper != id {
		if p, ok := data.PersonByID(upper); ok {
			return p, true
		}
	}
	return data.Person{}, false
}

func representativeByID(id string) (data.Representative, bool) {
	initPersonCrossMatches()
	r, ok := personCache.repByID[id]
	return r, ok
}

func formatPersonDisplayName(raw string) string {
	last, first, ok := strings.Cut(raw, ",")
	if !ok {
		return strings.TrimSpace(raw)
	}
	first = strings.TrimSpace(first)
	last = strings.TrimSpace(last)
	if first == "" {
		return last
	}
	if last == "" {
		return first
	}
	return first + " " + last
}

func containsWholeName(haystack, needle string) bool {
	if needle == "" || haystack == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)

		leftOK := start == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(haystack[:start])
			leftOK = !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}
		rightOK := end == len(haystack)
		if !rightOK {
			r, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}
		if leftOK && rightOK {
			return true
		}
		// Advance by at least one rune so a non-boundary prefix match cannot miss a later match.
		_, size := utf8.DecodeRuneInString(haystack[start:])
		if size <= 0 {
			return false
		}
		offset = start + size
	}
}

func questionsExtraSummary(extra int) string {
	if extra <= 0 {
		return ""
	}
	if extra == 1 {
		return "Vis det siste skriftlige spørsmålet"
	}
	return fmt.Sprintf("Vis de øvrige %d skriftlige spørsmålene", extra)
}

func evidenceMatchesPerson(e data.Evidence, p data.Person, displayName string) bool {
	actor := strings.TrimSpace(e.Actor)
	if actor == "" {
		return false
	}
	if containsWholeName(actor, displayName) {
		return true
	}
	return containsWholeName(actor, p.Name)
}

func buildPersonDetailView(ds *data.Dataset, p data.Person, snapshotDate string) personDetailView {
	party, _ := ds.Party(p.PartyID)
	rep, hasRep := representativeByID(p.ID)
	county := ""
	deputy := false
	displayName := formatPersonDisplayName(p.Name)
	if hasRep {
		county = rep.County
		deputy = rep.Deputy
		if rep.FirstName != "" && rep.LastName != "" {
			displayName = rep.FirstName + " " + rep.LastName
		}
	}
	seatBadge := "Stortingsrepresentant"
	if deputy {
		seatBadge = "Vararepresentant"
	}

	var roles []personRoleView
	var govBadges []personGovBadge
	seenGov := map[string]bool{}
	vervCount, interestCount := 0, 0
	hasActiveGov := false

	for _, r := range p.Roles {
		openLabel := "ikke avsluttet i registeret"
		if r.Role == "stortingsrepresentant" {
			openLabel = "sitter"
		}
		roles = append(roles, personRoleView{
			Label:        roleLabel(r.Role),
			Organisation: r.Organisation,
			Post:         r.Post,
			From:         r.From,
			To:           r.To,
			Open:         r.Holding(),
			OpenLabel:    openLabel,
			Snapshot:     r.SnapshotDated(),
			SourceURL:    r.SourceURL,
		})
		switch r.Role {
		case "verv":
			vervCount++
		case "selskapsinteresse":
			interestCount++
		case "statsrad", "statssekretar":
			lbl := r.Post
			if lbl == "" {
				lbl = roleLabel(r.Role)
			}
			active := r.Holding()
			if active {
				hasActiveGov = true
			}
			period := dateNO(r.From)
			if r.To != "" {
				period += "–" + dateNO(r.To)
			} else {
				period = "fra " + period
			}
			key := lbl + "|" + period
			if !seenGov[key] {
				seenGov[key] = true
				govBadges = append(govBadges, personGovBadge{
					Label:  lbl,
					Period: period,
					Active: active,
				})
			}
		}
	}

	// Verv history comparison (ended and new posts for this person).
	initPersonCrossMatches()
	historyFrom, historyTo := personCache.historyFrom, personCache.historyTo
	histKey := p.Name + "|" + p.PartyID
	historyEnded := append([]personHistoryItem(nil), personCache.historyEndedByKey[histKey]...)
	historyNew := append([]personHistoryItem(nil), personCache.historyNewByKey[histKey]...)

	// Committees paired with top hearing organisations.
	seats := data.CommitteesForPerson(p.ID)
	committees := make([]personCommitteeView, 0, len(seats))
	for _, seat := range seats {
		var topOrgs []personCommitteeOrgView
		if cachedOrgs, ok := personCache.topOrgsByCommittee[seat.CommitteeID]; ok {
			topOrgs = append([]personCommitteeOrgView(nil), cachedOrgs...)
		} else {
			rawOrgs := data.TopOrganisationsForCommittee(seat.CommitteeID, 8)
			topOrgs = make([]personCommitteeOrgView, 0, len(rawOrgs))
			for _, o := range rawOrgs {
				topOrgs = append(topOrgs, personCommitteeOrgView{
					Organisation: o.Organisation,
					Hearings:     o.Hearings,
					Submissions:  thousands(o.Submissions),
				})
			}
		}
		committees = append(committees, personCommitteeView{
			CommitteeID:   seat.CommitteeID,
			CommitteeName: seat.CommitteeName,
			Role:          seat.Role,
			IsChair:       seat.Role == "Leder",
			TopOrgs:       topOrgs,
		})
	}

	// Cross-register overlaps (verv/selskapsinteresser ∩ Partiloven donors ∩ Stortinget hearings).
	commNames := personCache.commNames
	joinCommittees := func(ids []string) string {
		names := make([]string, 0, len(ids))
		for _, id := range ids {
			if n, ok := commNames[id]; ok && n != "" {
				names = append(names, n)
			} else {
				names = append(names, id)
			}
		}
		return strings.Join(names, ", ")
	}
	rawMatches := personCrossMatches(p.ID)
	crossMatches := make([]personCrossMatchView, 0, len(rawMatches))
	for _, m := range rawMatches {
		donorParties := make([]personCrossDonorParty, 0, len(m.DonorParties))
		for _, dp := range m.DonorParties {
			donorParties = append(donorParties, personCrossDonorParty{
				PartyID:          dp.PartyID,
				PartyShort:       partyShortLabel(ds, dp.PartyID),
				TotalKr:          nok(dp.Amount),
				CentralKr:        nok(dp.CentralAmount),
				RegionalLocalKr:  nok(dp.RegionalLocalAmount),
				HasRegionalLocal: dp.RegionalLocalAmount > 0,
			})
		}
		hearingSummary := ""
		if m.MatchedHearing {
			hearingSummary = fmt.Sprintf("%s (%s, %s)",
				pluralNO(m.HearingCount, "høring", "høringer"),
				pluralNO(m.OralCount, "muntlig innlegg", "muntlige innlegg"),
				pluralNO(m.WrittenCount, "skriftlig innspill", "skriftlige innspill"),
			)
		}
		crossMatches = append(crossMatches, personCrossMatchView{
			RoleLabel:            roleLabel(m.Role),
			Post:                 m.Post,
			OrgName:              m.OrgName,
			MatchedDonor:         m.MatchedDonor,
			DonorParties:         donorParties,
			TotalDonatedKr:       nok(m.TotalDonated),
			DonorYears:           strings.Join(m.DonorYears, ", "),
			MatchedHearing:       m.MatchedHearing,
			HearingCount:         m.HearingCount,
			WrittenCount:         m.WrittenCount,
			OralCount:            m.OralCount,
			HearingSummaryText:   hearingSummary,
			CommitteesText:       joinCommittees(m.Committees),
			SharedCommitteesText: joinCommittees(m.SharedCommittees),
			SameCommittee:        m.SameCommittee,
		})
	}

	// Section 2: roll-call votes and 2026-2027 party-line deviations.
	pv, hasVoteRec := data.PersonVotesFor(p.ID)
	hasVotes := hasVoteRec && pv.Voted > 0
	voteHeadline := "Ingen registrert"
	voteSent := ""
	votedText, divisionsText, forText, motText, deviationText, sessionsText := "", "", "", "", "", ""
	var recentDevs []personDeviationView
	if hasVotes {
		voteHeadline = fmt.Sprintf("%s av %s", thousands(pv.Voted), thousands(pv.Divisions))
		voteSent = voteSentence(pv.Voted, pv.Divisions, pv.Deviation)
		votedText = thousands(pv.Voted)
		divisionsText = thousands(pv.Divisions)
		forText = thousands(pv.For)
		motText = thousands(pv.Mot)
		deviationText = thousands(pv.Deviation)
		sessionsText = strings.Join(pv.Sessions, ", ")

		sortedDevs := append([]data.PersonVoteDeviation(nil), pv.RecentDeviations...)
		sort.SliceStable(sortedDevs, func(i, j int) bool {
			if sortedDevs[i].Date != sortedDevs[j].Date {
				return sortedDevs[i].Date > sortedDevs[j].Date
			}
			return sortedDevs[i].VoteringID > sortedDevs[j].VoteringID
		})
		for _, d := range sortedDevs {
			sakURL := ""
			if d.SakID != "" {
				sakURL = "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + url.QueryEscape(d.SakID)
			}
			recentDevs = append(recentDevs, personDeviationView{
				VoteringID:     d.VoteringID,
				Date:           dateNO(d.Date),
				VoteLabel:      "Stemte " + d.Vote,
				PartyLineLabel: "Partilinje " + d.PartyLine,
				Forslag:        cleanProposalText(d.Forslag),
				SakID:          d.SakID,
				SakURL:         sakURL,
			})
		}
	}

	// Section 3: proposals and written questions.
	propSessionsShort := personCache.proposalSessionsShort
	propSessionsText := personCache.proposalSessionsText

	var proposals []personProposalView
	if cachedProps, ok := personCache.proposalsByPerson[p.ID]; ok {
		proposals = append([]personProposalView(nil), cachedProps...)
	} else {
		rawProps := data.ProposalsForPerson(p.ID)
		proposals = make([]personProposalView, 0, len(rawProps))
		for _, pr := range rawProps {
			proposals = append(proposals, personProposalView{
				ID:            pr.ID,
				Session:       pr.Session,
				Reference:     pr.Reference,
				Title:         pr.Title,
				Committee:     pr.Committee,
				Subjects:      strings.Join(pr.Subjects, ", "),
				ProposerCount: len(pr.Proposers),
				URL:           "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=" + url.QueryEscape(pr.ID),
			})
		}
	}

	var questions []personQuestionView
	if cachedQs, ok := personCache.questionsByPerson[p.ID]; ok {
		questions = append([]personQuestionView(nil), cachedQs...)
	} else {
		rawQs := data.QuestionsForPerson(p.ID)
		questions = make([]personQuestionView, 0, len(rawQs))
		for _, q := range rawQs {
			questions = append(questions, personQuestionView{
				ID:              q.ID,
				Number:          q.Number,
				Date:            dateNO(q.Date),
				ToMinisterTitle: q.ToMinisterTitle,
				Title:           q.Title,
				URL:             q.URL,
			})
		}
	}
	const visibleQuestionsLimit = 15
	var questionsVisible, questionsExtra []personQuestionView
	if len(questions) > visibleQuestionsLimit {
		questionsVisible = questions[:visibleQuestionsLimit]
		questionsExtra = questions[visibleQuestionsLimit:]
	} else {
		questionsVisible = questions
	}

	// Section 4: archived evidence mentioning this politician + party context.
	var evidenceItems []personEvidenceView
	for _, e := range ds.Evidence {
		if !evidenceMatchesPerson(e, p, displayName) {
			continue
		}
		st, ok := ds.Statement(e.StatementID)
		if !ok {
			continue
		}
		href := fmt.Sprintf("/utsagn/%d", st.Number)
		if e.PartyID != "" {
			href += "#party-" + e.PartyID
		}
		evidenceItems = append(evidenceItems, personEvidenceView{
			ID:              e.ID,
			StatementNumber: st.Number,
			StatementShort:  st.ShortName,
			Date:            dateNO(e.Date),
			RawDate:         e.Date,
			EvidenceType:    e.EvidenceType,
			EvidenceClass:   e.EvidenceClass,
			SourceTier:      e.SourceTier,
			Actor:           e.Actor,
			ScanSummary:     e.ScanSummary,
			VerbatimExcerpt: e.VerbatimExcerpt,
			SourceName:      e.SourceName,
			SourceURL:       e.SourceURL,
			StatementHref:   href,
		})
	}
	sort.SliceStable(evidenceItems, func(i, j int) bool {
		if evidenceItems[i].RawDate != evidenceItems[j].RawDate {
			return evidenceItems[i].RawDate > evidenceItems[j].RawDate
		}
		return evidenceItems[i].ID < evidenceItems[j].ID
	})

	donors2025 := personCache.topDonors2025ByParty[p.PartyID]
	topDonors := make([]pengerCentralDonor, 0, len(donors2025))
	for _, d := range donors2025 {
		topDonors = append(topDonors, pengerCentralDonor{
			PartyID:    p.PartyID,
			PartyShort: party.Short,
			PartyName:  party.Name,
			DonorName:  d.ContributorName,
			AmountKr:   nok(d.Amount),
		})
	}

	partnerID := defaultComparePartner(p.PartyID)
	partner, _ := ds.Party(partnerID)

	return personDetailView{
		Meta:                     personMeta(p, party, county),
		SnapshotDate:             snapshotDate,
		RegisterDate:             data.VervSnapshotDate(),
		Session:                  data.StortingSession(),
		PersonID:                 p.ID,
		DisplayName:              displayName,
		RegisterName:             p.Name,
		Party:                    party,
		County:                   county,
		Deputy:                   deputy,
		SeatBadge:                seatBadge,
		GovernmentRoles:          govBadges,
		HasActiveGov:             hasActiveGov,
		RoleCount:                len(roles),
		VervCount:                vervCount,
		InterestCount:            interestCount,
		InterestText:             pluralNO(interestCount, "selskapsinteresse", "selskapsinteresser"),
		CommitteeCount:           len(committees),
		ProposalCount:            len(proposals),
		QuestionCount:            len(questions),
		EvidenceCount:            len(evidenceItems),
		VoteHeadline:             voteHeadline,
		Roles:                    roles,
		HistoryFrom:              historyFrom,
		HistoryTo:                historyTo,
		HistoryEnded:             historyEnded,
		HistoryNew:               historyNew,
		Committees:               committees,
		CommitteeCoverage:        personCache.committeeCoverage,
		HearingSession:           personCache.hearingSession,
		HearingCoverage:          personCache.hearingCoverage,
		CrossMatches:             crossMatches,
		InfluenceDisclaimer:      data.InfluenceDisclaimer,
		HasVotes:                 hasVotes,
		VoteSentence:             voteSent,
		VotedText:                votedText,
		DivisionsText:            divisionsText,
		ForText:                  forText,
		MotText:                  motText,
		DeviationText:            deviationText,
		HistoricalDeviationCount: pv.Deviation,
		RecentDeviations:         recentDevs,
		SessionsText:             sessionsText,
		VoteCoverage:             personCache.voteCoverage,
		ProposalSession:          personCache.proposalSession,
		ProposalSessionsText:     propSessionsText,
		ProposalSessionsShort:    propSessionsShort,
		Proposals:                proposals,
		QuestionSession:          personCache.questionSession,
		QuestionsVisible:         questionsVisible,
		QuestionsExtra:           questionsExtra,
		QuestionsExtraSummary:    questionsExtraSummary(len(questionsExtra)),
		Evidence:                 evidenceItems,
		TopDonors2025:            topDonors,
		ComparePartnerID:         partnerID,
		ComparePartnerShort:      partner.Short,
	}
}
