package server

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// The power view: who holds the seats, what each party put on the table, and what
// the auditor published. Everything is derived from the three indexes at request
// time.
//
// The page exists because the three layers were ingested and unreadable. It puts
// seats beside proposals on purpose: seats are the resource a party was given,
// proposals are what it did with it, and neither number means much alone. Ap holds
// the most seats and files the fewest proposals; FrP holds the second-most and files
// the most. That contrast is the reason to show them in one table rather than three.
//
// What the page cannot show is stated on it: committee membership and alternates are
// not in the source, and the audit list is the recent reports rather than the whole
// archive.
type maktRow struct {
	ID           string
	Short        string
	Name         string
	Seats        int
	SeatShare    string
	SeatBarClass string
	Proposals    int
	PropShare    string
	PropBarClass string
	PerSeat      string
}

type hemicycleSeat struct {
	X     string
	Y     string
	Party string
	Short string
}

type maktAudit struct {
	Published   string
	Title       string
	Categories  string
	URL         string
	SourceLabel string
}

type maktHearingOrg struct {
	Name         string
	Hearings     int
	OralCount    int
	WrittenCount int
	BarClass     string
}

type maktCommitteeHearing struct {
	ID                    string
	Name                  string
	Hearings              int
	HearingsWithOral      int
	OralAppearances       int
	HearingsWithSubs      int
	Submissions           int
	DistinctOrganisations int
}

type maktView struct {
	Meta                  pageMeta
	SnapshotDate          string
	Rows                  []maktRow
	HemicycleSeats        []hemicycleSeat
	SeatTotal             int
	ProposalTotal         int
	ProposalSessionsLabel string
	ProposalBreakdownText string
	Session               string
	Audits                []maktAudit
	AuditCount            int
	AuditCountText        string
	RiksrevisjonenCount   int
	RiksrevisjonenText    string
	StortingetAuditCount  int
	StortingetAuditText   string
	// Refusals, so a reader sees the edges of the map rather than assuming them.
	CommitteeRefusal string
	ArchiveRefusal   string

	HearingSession             string
	HearingCount               int
	HearingCountText           string
	HearingWithOralCount       int
	HearingWithOralText        string
	HearingOralAppearances     string
	HearingOralAppearancesRaw  int
	HearingOralAppearancesText string
	HearingOralOrgCount        string
	HearingOralOrgCountRaw     int
	HearingOralOrgText         string
	HearingWithSubsCount       int
	HearingWithSubsText        string
	HearingHTTP500Count        int
	HearingHTTP500Text         string
	HearingSubmissionCount     string
	HearingSubmissionCountRaw  int
	HearingSubmissionText      string
	HearingOrgCount            string
	HearingOrgCountRaw         int
	HearingOrgText             string
	HearingCombinedOrgCount    string
	HearingCombinedOrgCountRaw int
	HearingCombinedOrgText     string
	TopHearingOrgs             []maktHearingOrg
	CommitteeHearings          []maktCommitteeHearing
}

// pctStepClass rounds a percentage in 0..100 to the nearest 5% step class ("pct-0" .. "pct-100").
func pctStepClass(pct float64) string {
	step := int(math.Round(pct/5.0)) * 5
	if step < 0 {
		step = 0
	}
	if step > 100 {
		step = 100
	}
	return fmt.Sprintf("pct-%d", step)
}

func buildMaktView(snapshotDate string) maktView {
	short := map[string]string{}
	name := map[string]string{}
	for _, p := range data.Store.Parties {
		short[p.ID] = p.Short
		name[p.ID] = p.Name
	}

	seats := data.SeatCounts()
	proposals := data.ProposalsPerParty()
	total := data.SeatTotal()

	maxSeat := 0
	maxProp := 0
	proposalSum := 0
	for _, id := range data.SeatRanking() {
		if seats[id] > maxSeat {
			maxSeat = seats[id]
		}
		if proposals[id] > maxProp {
			maxProp = proposals[id]
		}
		proposalSum += proposals[id]
	}

	var rows []maktRow
	for _, id := range data.SeatRanking() {
		share := ""
		if total > 0 {
			share = percent(100 * float64(seats[id]) / float64(total))
		}
		propShare := ""
		if proposalSum > 0 {
			propShare = percent(100 * float64(proposals[id]) / float64(proposalSum))
		}
		perSeat := ""
		if seats[id] > 0 && proposals[id] > 0 {
			perSeat = percent(float64(proposals[id]) / float64(seats[id]) * 100)
		}
		seatBar := "pct-0"
		if maxSeat > 0 {
			seatBar = pctStepClass(100 * float64(seats[id]) / float64(maxSeat))
		}
		propBar := "pct-0"
		if maxProp > 0 {
			propBar = pctStepClass(100 * float64(proposals[id]) / float64(maxProp))
		}
		rows = append(rows, maktRow{
			ID:           id,
			Short:        short[id],
			Name:         name[id],
			Seats:        seats[id],
			SeatShare:    share,
			SeatBarClass: seatBar,
			Proposals:    proposals[id],
			PropShare:    propShare,
			PropBarClass: propBar,
			PerSeat:      perSeat,
		})
	}

	var audits []maktAudit
	rrCount, stAuditCount := 0, 0
	for _, a := range data.AuditReports() {
		cats := ""
		for i, c := range a.Categories {
			if i > 0 {
				cats += ", "
			}
			cats += c
		}
		srcLabel := "riksrevisjonen.no"
		if strings.Contains(a.URL, "stortinget.no") {
			srcLabel = "Stortinget (Dokument 3)"
			stAuditCount++
		} else {
			rrCount++
		}
		audits = append(audits, maktAudit{
			Published:   a.Published,
			Title:       a.Title,
			Categories:  cats,
			URL:         a.URL,
			SourceLabel: srcLabel,
		})
	}

	ci := data.CommitteeSummary()
	rosters := data.CommitteeRosters()
	committeeSeats := 0
	for _, r := range rosters {
		committeeSeats += len(r.Members)
	}
	committeeRefusal := ""
	if _, ok := data.CommitteeMembershipRefusal(); ok || len(rosters) > 0 {
		if len(rosters) > 0 {
			extra := ""
			if len(ci.Unpublished) > 0 {
				extra = fmt.Sprintf(", pluss %d upubliserte organer uten medlemsliste", len(ci.Unpublished))
			}
			committeeRefusal = fmt.Sprintf(
				"Stortingets eksport-API utleverer ikke historiske komitémedlemskap, men dagens sammensetning for %d komiteer (%d plasser%s, sesjon %s) er hentet fra Stortingets komitésider og vises som øyeblikksbilde på /personer (uten start- eller sluttdato).",
				len(rosters), committeeSeats, extra, ci.Session,
			)
		} else {
			committeeRefusal = "Stortingets eksport-API utleverer ikke historiske komitémedlemskap."
		}
	}

	archiveRefusal := ""
	if _, ok := data.AuditArchiveRefusal(); ok || len(audits) > 0 {
		archiveRefusal = fmt.Sprintf(
			"Riksrevisjonens nettside lister bare de %d siste rapportene statisk, og de øvrige %d er hentet fra Stortingets Dokument 3-oversikt (2026–2027); eldre rapporter i arkivet krever søk hos kilden og er ikke samlet inn her.",
			rrCount, stAuditCount,
		)
	}

	propSessions := data.ProposalSessions()
	propSessionsLabel := joinNorwegianList(propSessions)
	bySession := data.ProposalsBySession()
	propParts := make([]string, 0, len(propSessions))
	for _, ses := range propSessions {
		propParts = append(propParts, fmt.Sprintf("%d fra %s", len(bySession[ses]), ses))
	}
	propBreakdownText := joinNorwegianList(propParts)

	hs := data.HearingsSummary()
	topOrgs := data.TopHearingOrganisationsWithMode("all", 10)
	maxHearings := 0
	for _, o := range topOrgs {
		if o.HearingCount > maxHearings {
			maxHearings = o.HearingCount
		}
	}
	hearingOrgs := make([]maktHearingOrg, 0, len(topOrgs))
	for _, o := range topOrgs {
		bar := "pct-0"
		if maxHearings > 0 {
			bar = pctStepClass(100 * float64(o.HearingCount) / float64(maxHearings))
		}
		hearingOrgs = append(hearingOrgs, maktHearingOrg{
			Name:         o.Organisation,
			Hearings:     o.HearingCount,
			OralCount:    o.OralCount,
			WrittenCount: o.WrittenCount,
			BarClass:     bar,
		})
	}
	commStats := data.CommitteeHearingStats()
	committeeHearings := make([]maktCommitteeHearing, 0, len(commStats))
	for _, cs := range commStats {
		committeeHearings = append(committeeHearings, maktCommitteeHearing{
			ID:                    cs.KomiteID,
			Name:                  cs.Komite,
			Hearings:              cs.Hearings,
			HearingsWithOral:      cs.HearingsWithOral,
			OralAppearances:       cs.OralAppearances,
			HearingsWithSubs:      cs.HearingsWithSubmissions,
			Submissions:           cs.Submissions,
			DistinctOrganisations: cs.DistinctOrganisations,
		})
	}

	return withMaktInflections(maktView{
		Meta: meta("Makt · seter, forslag og revisjon",
			"Hvem som har setene, hva hvert parti la på bordet, og hva Riksrevisjonen har publisert.",
			"/makt"),
		SnapshotDate:               snapshotDate,
		Rows:                       rows,
		HemicycleSeats:             buildHemicycleSeats(seats, short),
		SeatTotal:                  total,
		ProposalTotal:              len(data.Proposals()),
		ProposalSessionsLabel:      propSessionsLabel,
		ProposalBreakdownText:      propBreakdownText,
		Session:                    data.StortingSession(),
		Audits:                     audits,
		AuditCount:                 len(audits),
		RiksrevisjonenCount:        rrCount,
		StortingetAuditCount:       stAuditCount,
		CommitteeRefusal:           committeeRefusal,
		ArchiveRefusal:             archiveRefusal,
		HearingSession:             hs.Session,
		HearingCount:               hs.Hearings,
		HearingWithOralCount:       hs.OralHearings,
		HearingOralAppearances:     thousands(hs.OralAppearances),
		HearingOralAppearancesRaw:  hs.OralAppearances,
		HearingOralOrgCount:        thousands(hs.OralOrgs),
		HearingOralOrgCountRaw:     hs.OralOrgs,
		HearingWithSubsCount:       hs.HearingsWithWritten,
		HearingHTTP500Count:        hs.HearingsHTTP500NoData,
		HearingSubmissionCount:     thousands(hs.Submissions),
		HearingSubmissionCountRaw:  hs.Submissions,
		HearingOrgCount:            thousands(hs.WrittenOrgs),
		HearingOrgCountRaw:         hs.WrittenOrgs,
		HearingCombinedOrgCount:    thousands(hs.CombinedOrgs),
		HearingCombinedOrgCountRaw: hs.CombinedOrgs,
		TopHearingOrgs:             hearingOrgs,
		CommitteeHearings:          committeeHearings,
	})
}

func withMaktInflections(v maktView) maktView {
	v.AuditCountText = pluralNO(v.AuditCount, "nyere rapport eller revisjonssak", "nyere rapporter og revisjonssaker")
	v.RiksrevisjonenText = formatAuditRRCount(v.RiksrevisjonenCount)
	v.StortingetAuditText = pluralNO(v.StortingetAuditCount, "Dokument 3-sak", "Dokument 3-saker")
	v.HearingCountText = pluralNO(v.HearingCount, "komitéhøring", "komitéhøringer")
	v.HearingWithOralText = pluralNO(v.HearingWithOralCount, "høring", "høringer")
	v.HearingOralAppearancesText = pluralNO(v.HearingOralAppearancesRaw, "muntlig høringsopptreden", "muntlige høringsopptredener")
	v.HearingOralOrgText = pluralNO(v.HearingOralOrgCountRaw, "ulik organisasjon", "ulike organisasjoner")
	v.HearingWithSubsText = pluralNO(v.HearingWithSubsCount, "høring", "høringer")
	v.HearingHTTP500Text = pluralNO(v.HearingHTTP500Count, "høring", "høringer")
	v.HearingSubmissionText = pluralNO(v.HearingSubmissionCountRaw, "skriftlig innspill", "skriftlige innspill")
	v.HearingOrgText = pluralNO(v.HearingOrgCountRaw, "ulik organisasjon", "ulike organisasjoner")
	v.HearingCombinedOrgText = pluralNO(v.HearingCombinedOrgCountRaw, "samlet ulik organisasjon", "samlet ulike organisasjoner")
	return v
}

// buildHemicycleSeats lays out the Storting seats across 6 concentric semicircular
// rings (21+24+27+30+32+35 = 169) and assigns parties in parliamentary seating
// order from left to right (R, SV, Ap, Sp, MDG, V, KrF, H, FrP) by angle.
func buildHemicycleSeats(seats map[string]int, short map[string]string) []hemicycleSeat {
	ringCounts := []int{21, 24, 27, 30, 32, 35}
	ringRadii := []float64{82, 102, 122, 142, 162, 182}
	const cx, cy = 200.0, 196.0

	type pos struct {
		x, y  float64
		angle float64
		ring  int
	}
	var positions []pos
	for rIdx, count := range ringCounts {
		radius := ringRadii[rIdx]
		for i := 0; i < count; i++ {
			frac := 0.5
			if count > 1 {
				frac = float64(i) / float64(count-1)
			}
			// Angle from pi (left) to 0 (right)
			theta := math.Pi * (1.0 - frac)
			x := cx + radius*math.Cos(theta)
			y := cy - radius*math.Sin(theta)
			positions = append(positions, pos{x: x, y: y, angle: theta, ring: rIdx})
		}
	}
	// Sort from left (theta = pi) to right (theta = 0), inner ring first on ties.
	sort.Slice(positions, func(i, j int) bool {
		if math.Abs(positions[i].angle-positions[j].angle) > 1e-6 {
			return positions[i].angle > positions[j].angle
		}
		return positions[i].ring < positions[j].ring
	})

	parliamentOrder := []string{"rodt", "sv", "ap", "sp", "mdg", "v", "krf", "h", "frp"}
	var partyList []string
	for _, id := range parliamentOrder {
		for k := 0; k < seats[id]; k++ {
			partyList = append(partyList, id)
		}
	}
	// Append any remaining seats in deterministic key order if total > len(partyList)
	var remaining []string
	for id := range seats {
		found := false
		for _, p := range parliamentOrder {
			if p == id {
				found = true
				break
			}
		}
		if !found {
			remaining = append(remaining, id)
		}
	}
	sort.Strings(remaining)
	for _, id := range remaining {
		for k := 0; k < seats[id]; k++ {
			partyList = append(partyList, id)
		}
	}

	limit := len(positions)
	if len(partyList) < limit {
		limit = len(partyList)
	}
	out := make([]hemicycleSeat, 0, limit)
	for i := 0; i < limit; i++ {
		p := partyList[i]
		out = append(out, hemicycleSeat{
			X:     fmt.Sprintf("%.1f", positions[i].x),
			Y:     fmt.Sprintf("%.1f", positions[i].y),
			Party: p,
			Short: short[p],
		})
	}
	return out
}
