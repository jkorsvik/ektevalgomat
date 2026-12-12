package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// The hearings index is generated data from Stortinget's open data export
// (horinger, horingsinnspill, and horingsprogram), built by
// tools/analytics/build_hearings_index.py.
//
// It tracks access to parliamentary committee hearings: which committees hold
// hearings, how many written submissions and oral hearing appearances were
// recorded, and which organisations appear. Free-text `tekst` from submissions
// and presenter names/titles after `;` in oral schedules are never stored.
//
//go:embed hearings/index.json
var hearingsIndexJSON []byte

// HearingSubmission is one written submission or oral appearance entry on a hearing.
type HearingSubmission struct {
	Organisation string `json:"organisasjon"`
	Dato         string `json:"dato"`
}

// Hearing is one committee hearing in a Stortinget session.
type Hearing struct {
	HearingID         int                 `json:"hearing_id"`
	Komite            string              `json:"komite"`
	KomiteID          string              `json:"komite_id"`
	Status            string              `json:"status"`
	StartDato         string              `json:"start_dato"`
	SakID             *int                `json:"sak_id"`
	SakTittel         string              `json:"sak_tittel"`
	NSubmissions      int                 `json:"n_submissions"`
	Organisasjoner    []HearingSubmission `json:"organisasjoner"`
	NOral             int                 `json:"n_oral"`
	OralOrganisations []HearingSubmission `json:"oral_organisations"`
	Error             string              `json:"error,omitempty"`
	OralError         string              `json:"oral_error,omitempty"`
}

// HearingOrgStat counts how many distinct hearings and total appearances
// an organisation has in a single mode (written or oral).
type HearingOrgStat struct {
	Organisation string `json:"organisasjon"`
	Hearings     int    `json:"hearings"`
	Submissions  int    `json:"submissions"`
}

// HearingOrganisation aggregates an organisation's participation across written
// submissions, oral testimony, and committees.
type HearingOrganisation struct {
	Organisation    string
	HearingCount    int
	WrittenCount    int
	OralCount       int
	WrittenHearings int
	OralHearings    int
	Committees      []string
}

// HearingCommitteeStat summarizes hearing activity for one standing committee.
type HearingCommitteeStat struct {
	KomiteID                string           `json:"komite_id"`
	Komite                  string           `json:"komite"`
	Hearings                int              `json:"hearings"`
	HearingsWithSubmissions int              `json:"hearings_with_submissions"`
	Submissions             int              `json:"submissions"`
	DistinctOrganisations   int              `json:"distinct_organisasjoner"`
	HearingsWithOral        int              `json:"hearings_with_oral"`
	OralAppearances         int              `json:"oral_appearances"`
	DistinctOralOrgs        int              `json:"distinct_oral_organisasjoner"`
	TopOrganisations        []HearingOrgStat `json:"top_organisasjoner"`
	TopOralOrgs             []HearingOrgStat `json:"top_oral_organisasjoner"`
}

// HearingSummary summarizes the embedded hearing index, derived directly from
// the underlying hearing rows. Written and oral counts are kept strictly separate.
type HearingSummary struct {
	Session                 string
	GeneratedAt             string
	Hearings                int
	HearingsWithSubmissions int
	HearingsWithWritten     int
	HearingsHTTP500NoData   int
	FailedCount             int
	Submissions             int
	DistinctOrganisations   int
	DistinctOrgs            int
	WrittenOrgs             int
	HearingsWithOral        int
	OralHearings            int
	OralAppearances         int
	OralOrgs                int
	CombinedOrgs            int
	OralFailedCount         int
}

type hearingStoredSummary struct {
	Hearings                int  `json:"hearings"`
	HearingsWithSubmissions int  `json:"hearings_with_submissions"`
	HearingsWithWritten     int  `json:"hearings_with_written"`
	HearingsHTTP500NoData   int  `json:"hearings_http_500_no_data"`
	Submissions             int  `json:"submissions"`
	DistinctOrganisasjoner  *int `json:"distinct_organisasjoner"`
	HearingsWithOral        int  `json:"hearings_with_oral"`
	HearingsWithAny         int  `json:"hearings_with_any"`
	OralAppearances         int  `json:"oral_appearances"`
	DistinctOralOrgs        int  `json:"distinct_oral_organisasjoner"`
	DistinctAllOrgs         int  `json:"distinct_all_organisasjoner"`
	OralErrors              int  `json:"oral_errors"`
}

type hearingsIndexFile struct {
	GeneratedAt           string                 `json:"generated_at"`
	Session               string                 `json:"session"`
	Hearings              []Hearing              `json:"hearings"`
	TopOrganisasjoner     []HearingOrgStat       `json:"top_organisasjoner"`
	TopOralOrganisasjoner []HearingOrgStat       `json:"top_oral_organisasjoner"`
	Committees            []HearingCommitteeStat `json:"committees"`
	Summary               hearingStoredSummary   `json:"summary"`
}

var hearingsIndexDoc = mustLoadHearings()

func mustLoadHearings() hearingsIndexFile {
	if strings.Contains(string(hearingsIndexJSON), `"tekst"`) {
		panic(`internal/data/hearings/index.json contains forbidden "tekst" field`)
	}
	var idx hearingsIndexFile
	if err := json.Unmarshal(hearingsIndexJSON, &idx); err != nil {
		panic(fmt.Sprintf("internal/data/hearings/index.json is not valid: %v", err))
	}
	if len(idx.Hearings) == 0 {
		panic("internal/data/hearings/index.json holds no hearings; run tools/analytics/build_hearings_index.py")
	}
	if idx.Session == "" || idx.GeneratedAt == "" {
		panic("internal/data/hearings/index.json has no provenance")
	}
	return idx
}

func normalizeHearingOrgKey(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

func isAllCapsOrg(s string) bool {
	hasLetter := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			hasLetter = true
			if unicode.IsLower(r) {
				return false
			}
		}
	}
	return hasLetter
}

// HearingsSummary returns session-level counts derived from the embedded hearings.
func HearingsSummary() HearingSummary {
	distinctWritten := map[string]bool{}
	distinctOral := map[string]bool{}
	distinctCombined := map[string]bool{}
	withSubs := 0
	withOral := 0
	http500 := 0
	oralErrors := 0
	totalSubs := 0
	totalOral := 0
	for _, h := range hearingsIndexDoc.Hearings {
		if len(h.Organisasjoner) > 0 {
			withSubs++
		}
		if len(h.OralOrganisations) > 0 {
			withOral++
		}
		if strings.Contains(h.Error, "HTTP Error 500") {
			http500++
		}
		if h.OralError != "" {
			oralErrors++
		}
		totalSubs += len(h.Organisasjoner)
		for _, s := range h.Organisasjoner {
			org := strings.TrimSpace(s.Organisation)
			if org != "" {
				distinctWritten[org] = true
				distinctCombined[normalizeHearingOrgKey(org)] = true
			}
		}
		totalOral += len(h.OralOrganisations)
		for _, o := range h.OralOrganisations {
			org := strings.TrimSpace(o.Organisation)
			if org != "" {
				distinctOral[org] = true
				distinctCombined[normalizeHearingOrgKey(org)] = true
			}
		}
	}
	return HearingSummary{
		Session:                 hearingsIndexDoc.Session,
		GeneratedAt:             hearingsIndexDoc.GeneratedAt,
		Hearings:                len(hearingsIndexDoc.Hearings),
		HearingsWithSubmissions: withSubs,
		HearingsWithWritten:     withSubs,
		HearingsHTTP500NoData:   http500,
		FailedCount:             http500,
		Submissions:             totalSubs,
		DistinctOrganisations:   len(distinctWritten),
		DistinctOrgs:            len(distinctWritten),
		WrittenOrgs:             len(distinctWritten),
		HearingsWithOral:        withOral,
		OralHearings:            withOral,
		OralAppearances:         totalOral,
		OralOrgs:                len(distinctOral),
		CombinedOrgs:            len(distinctCombined),
		OralFailedCount:         oralErrors,
	}
}

func aggregateHearingOrganisations(hearings []Hearing, limit int, oral bool) []HearingOrgStat {
	if limit <= 0 || len(hearings) == 0 {
		return nil
	}
	type counts struct {
		hearings    int
		submissions int
	}
	byOrg := map[string]*counts{}
	for _, h := range hearings {
		seen := map[string]bool{}
		entries := h.Organisasjoner
		if oral {
			entries = h.OralOrganisations
		}
		for _, s := range entries {
			org := strings.TrimSpace(s.Organisation)
			if org == "" {
				continue
			}
			c := byOrg[org]
			if c == nil {
				c = &counts{}
				byOrg[org] = c
			}
			c.submissions++
			if !seen[org] {
				seen[org] = true
				c.hearings++
			}
		}
	}
	out := make([]HearingOrgStat, 0, len(byOrg))
	for org, c := range byOrg {
		out = append(out, HearingOrgStat{
			Organisation: org,
			Hearings:     c.hearings,
			Submissions:  c.submissions,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Hearings != out[j].Hearings {
			return out[i].Hearings > out[j].Hearings
		}
		if out[i].Submissions != out[j].Submissions {
			return out[i].Submissions > out[j].Submissions
		}
		return out[i].Organisation < out[j].Organisation
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// TopHearingOrganisations returns the top organisations by distinct hearings
// (ties broken by total written submissions, then name). Returns nil when limit <= 0.
func TopHearingOrganisations(limit int) []HearingOrgStat {
	return aggregateHearingOrganisations(hearingsIndexDoc.Hearings, limit, false)
}

// TopHearingOrganisationsWithMode aggregates hearing participation across
// "written", "oral", or "all" ("combined") modes, returning up to limit entries
// with committee tags and mode-specific counts.
func TopHearingOrganisationsWithMode(mode string, limit int) []HearingOrganisation {
	if limit <= 0 {
		return nil
	}
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "combined" {
		m = "all"
	}
	if m != "written" && m != "oral" && m != "all" {
		return nil
	}

	type variantStats struct {
		count int
		mixed bool
	}
	type orgAgg struct {
		writtenHearings map[int]bool
		oralHearings    map[int]bool
		allHearings     map[int]bool
		writtenCount    int
		oralCount       int
		committees      map[string]bool
		variants        map[string]*variantStats
	}

	byKey := map[string]*orgAgg{}
	addEntry := func(hid int, komiteID, rawOrg string, isOral bool) {
		disp := strings.Join(strings.Fields(strings.TrimSpace(rawOrg)), " ")
		if disp == "" {
			return
		}
		key := normalizeHearingOrgKey(disp)
		a := byKey[key]
		if a == nil {
			a = &orgAgg{
				writtenHearings: map[int]bool{},
				oralHearings:    map[int]bool{},
				allHearings:     map[int]bool{},
				committees:      map[string]bool{},
				variants:        map[string]*variantStats{},
			}
			byKey[key] = a
		}
		a.allHearings[hid] = true
		if isOral {
			a.oralCount++
			a.oralHearings[hid] = true
		} else {
			a.writtenCount++
			a.writtenHearings[hid] = true
		}
		if komiteID != "" {
			a.committees[komiteID] = true
		}
		vs := a.variants[disp]
		if vs == nil {
			vs = &variantStats{mixed: !isAllCapsOrg(disp)}
			a.variants[disp] = vs
		}
		vs.count++
	}

	for _, h := range hearingsIndexDoc.Hearings {
		if m == "written" || m == "all" {
			for _, s := range h.Organisasjoner {
				addEntry(h.HearingID, h.KomiteID, s.Organisation, false)
			}
		}
		if m == "oral" || m == "all" {
			for _, o := range h.OralOrganisations {
				addEntry(h.HearingID, h.KomiteID, o.Organisation, true)
			}
		}
	}

	out := make([]HearingOrganisation, 0, len(byKey))
	for _, a := range byKey {
		bestName := ""
		bestMixed := false
		bestCount := 0
		for cand, vs := range a.variants {
			if bestName == "" ||
				(vs.mixed != bestMixed && vs.mixed) ||
				(vs.mixed == bestMixed && vs.count > bestCount) ||
				(vs.mixed == bestMixed && vs.count == bestCount && cand < bestName) {
				bestName = cand
				bestMixed = vs.mixed
				bestCount = vs.count
			}
		}
		comms := make([]string, 0, len(a.committees))
		for c := range a.committees {
			comms = append(comms, c)
		}
		sort.Strings(comms)

		hc := len(a.allHearings)
		switch m {
		case "written":
			hc = len(a.writtenHearings)
		case "oral":
			hc = len(a.oralHearings)
		}

		out = append(out, HearingOrganisation{
			Organisation:    bestName,
			HearingCount:    hc,
			WrittenCount:    a.writtenCount,
			OralCount:       a.oralCount,
			WrittenHearings: len(a.writtenHearings),
			OralHearings:    len(a.oralHearings),
			Committees:      comms,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].HearingCount != out[j].HearingCount {
			return out[i].HearingCount > out[j].HearingCount
		}
		totI := out[i].WrittenCount + out[i].OralCount
		totJ := out[j].WrittenCount + out[j].OralCount
		if totI != totJ {
			return totI > totJ
		}
		return out[i].Organisation < out[j].Organisation
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// HearingsForCommittee returns all hearings for a Stortinget committee id
// (e.g. "FINANS"), ordered newest first then by hearing id.
func HearingsForCommittee(komiteID string) []Hearing {
	if komiteID == "" {
		return nil
	}
	var out []Hearing
	for _, h := range hearingsIndexDoc.Hearings {
		if h.KomiteID == komiteID {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartDato != out[j].StartDato {
			return out[i].StartDato > out[j].StartDato
		}
		return out[i].HearingID < out[j].HearingID
	})
	return out
}

// TopOrganisationsForCommittee returns the top organisations heard in written
// submissions by one committee, ordered deterministically by distinct hearings
// descending, submissions descending, and organisation name ascending.
func TopOrganisationsForCommittee(komiteID string, limit int) []HearingOrgStat {
	if komiteID == "" || limit <= 0 {
		return nil
	}
	return aggregateHearingOrganisations(HearingsForCommittee(komiteID), limit, false)
}

// TopOralOrganisationsForCommittee returns the top organisations testifying
// orally before one committee, ordered deterministically.
func TopOralOrganisationsForCommittee(komiteID string, limit int) []HearingOrgStat {
	if komiteID == "" || limit <= 0 {
		return nil
	}
	return aggregateHearingOrganisations(HearingsForCommittee(komiteID), limit, true)
}

// CommitteeHearingStats returns per-committee hearing, written, and oral counts,
// ordered by hearings descending, submissions descending, and committee id.
func CommitteeHearingStats() []HearingCommitteeStat {
	grouped := map[string][]Hearing{}
	names := map[string]string{}
	for _, h := range hearingsIndexDoc.Hearings {
		if h.KomiteID == "" {
			continue
		}
		grouped[h.KomiteID] = append(grouped[h.KomiteID], h)
		if h.Komite != "" && names[h.KomiteID] == "" {
			names[h.KomiteID] = h.Komite
		}
	}
	out := make([]HearingCommitteeStat, 0, len(grouped))
	for cid, hs := range grouped {
		withSubs := 0
		withOral := 0
		totalSubs := 0
		totalOral := 0
		distinctWritten := map[string]bool{}
		distinctOral := map[string]bool{}
		for _, h := range hs {
			if len(h.Organisasjoner) > 0 {
				withSubs++
			}
			if len(h.OralOrganisations) > 0 {
				withOral++
			}
			totalSubs += len(h.Organisasjoner)
			for _, s := range h.Organisasjoner {
				org := strings.TrimSpace(s.Organisation)
				if org != "" {
					distinctWritten[org] = true
				}
			}
			totalOral += len(h.OralOrganisations)
			for _, o := range h.OralOrganisations {
				org := strings.TrimSpace(o.Organisation)
				if org != "" {
					distinctOral[org] = true
				}
			}
		}
		out = append(out, HearingCommitteeStat{
			KomiteID:                cid,
			Komite:                  names[cid],
			Hearings:                len(hs),
			HearingsWithSubmissions: withSubs,
			Submissions:             totalSubs,
			DistinctOrganisations:   len(distinctWritten),
			HearingsWithOral:        withOral,
			OralAppearances:         totalOral,
			DistinctOralOrgs:        len(distinctOral),
			TopOrganisations:        aggregateHearingOrganisations(hs, 10, false),
			TopOralOrgs:             aggregateHearingOrganisations(hs, 10, true),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Hearings != out[j].Hearings {
			return out[i].Hearings > out[j].Hearings
		}
		if out[i].Submissions != out[j].Submissions {
			return out[i].Submissions > out[j].Submissions
		}
		return out[i].KomiteID < out[j].KomiteID
	})
	return out
}
