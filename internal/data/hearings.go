package data

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// The hearings index is generated data from Stortinget's open data export
// (horinger and horingsinnspill), built by tools/analytics/build_hearings_index.py.
//
// It tracks access to parliamentary committee hearings: which committees hold
// hearings, how many written submissions were filed, and which organisations
// appear. Free-text `tekst` from submissions is never fetched or stored because
// it can name individuals.
//
//go:embed hearings/index.json
var hearingsIndexJSON []byte

// HearingSubmission is one written submission entry on a hearing.
type HearingSubmission struct {
	Organisation string `json:"organisasjon"`
	Dato         string `json:"dato"`
}

// Hearing is one committee hearing in a Stortinget session.
type Hearing struct {
	HearingID      int                 `json:"hearing_id"`
	Komite         string              `json:"komite"`
	KomiteID       string              `json:"komite_id"`
	Status         string              `json:"status"`
	StartDato      string              `json:"start_dato"`
	SakID          *int                `json:"sak_id"`
	SakTittel      string              `json:"sak_tittel"`
	NSubmissions   int                 `json:"n_submissions"`
	Organisasjoner []HearingSubmission `json:"organisasjoner"`
	Error          string              `json:"error,omitempty"`
}

// HearingOrgStat counts how many distinct hearings and total written
// submissions an organisation appears in.
type HearingOrgStat struct {
	Organisation string `json:"organisasjon"`
	Hearings     int    `json:"hearings"`
	Submissions  int    `json:"submissions"`
}

// HearingCommitteeStat summarizes hearing activity for one standing committee.
type HearingCommitteeStat struct {
	KomiteID                string           `json:"komite_id"`
	Komite                  string           `json:"komite"`
	Hearings                int              `json:"hearings"`
	HearingsWithSubmissions int              `json:"hearings_with_submissions"`
	Submissions             int              `json:"submissions"`
	DistinctOrganisations   int              `json:"distinct_organisasjoner"`
	TopOrganisations        []HearingOrgStat `json:"top_organisasjoner"`
}

// HearingSummary summarizes the embedded hearing index, derived directly from
// the underlying hearing rows.
type HearingSummary struct {
	Session                 string
	GeneratedAt             string
	Hearings                int
	HearingsWithSubmissions int
	HearingsHTTP500NoData   int
	Submissions             int
	DistinctOrganisations   int
}

type hearingStoredSummary struct {
	Hearings                int  `json:"hearings"`
	HearingsWithSubmissions int  `json:"hearings_with_submissions"`
	HearingsHTTP500NoData   int  `json:"hearings_http_500_no_data"`
	Submissions             int  `json:"submissions"`
	DistinctOrganisasjoner  *int `json:"distinct_organisasjoner"`
}

type hearingsIndexFile struct {
	GeneratedAt       string                 `json:"generated_at"`
	Session           string                 `json:"session"`
	Hearings          []Hearing              `json:"hearings"`
	TopOrganisasjoner []HearingOrgStat       `json:"top_organisasjoner"`
	Committees        []HearingCommitteeStat `json:"committees"`
	Summary           hearingStoredSummary   `json:"summary"`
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

// HearingsSummary returns session-level counts derived from the embedded hearings.
func HearingsSummary() HearingSummary {
	distinctOrgs := map[string]bool{}
	withSubs := 0
	http500 := 0
	totalSubs := 0
	for _, h := range hearingsIndexDoc.Hearings {
		if len(h.Organisasjoner) > 0 {
			withSubs++
		}
		if strings.Contains(h.Error, "HTTP Error 500") {
			http500++
		}
		totalSubs += len(h.Organisasjoner)
		for _, s := range h.Organisasjoner {
			org := strings.TrimSpace(s.Organisation)
			if org != "" {
				distinctOrgs[org] = true
			}
		}
	}
	return HearingSummary{
		Session:                 hearingsIndexDoc.Session,
		GeneratedAt:             hearingsIndexDoc.GeneratedAt,
		Hearings:                len(hearingsIndexDoc.Hearings),
		HearingsWithSubmissions: withSubs,
		HearingsHTTP500NoData:   http500,
		Submissions:             totalSubs,
		DistinctOrganisations:   len(distinctOrgs),
	}
}

func aggregateHearingOrganisations(hearings []Hearing, limit int) []HearingOrgStat {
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
		for _, s := range h.Organisasjoner {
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
	return aggregateHearingOrganisations(hearingsIndexDoc.Hearings, limit)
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

// TopOrganisationsForCommittee returns the top organisations heard by one
// committee, ordered deterministically by distinct hearings descending,
// submissions descending, and organisation name ascending.
func TopOrganisationsForCommittee(komiteID string, limit int) []HearingOrgStat {
	if komiteID == "" || limit <= 0 {
		return nil
	}
	return aggregateHearingOrganisations(HearingsForCommittee(komiteID), limit)
}

// CommitteeHearingStats returns per-committee hearing and submission counts,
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
		totalSubs := 0
		distinctOrgs := map[string]bool{}
		for _, h := range hs {
			if len(h.Organisasjoner) > 0 {
				withSubs++
			}
			totalSubs += len(h.Organisasjoner)
			for _, s := range h.Organisasjoner {
				org := strings.TrimSpace(s.Organisation)
				if org != "" {
					distinctOrgs[org] = true
				}
			}
		}
		out = append(out, HearingCommitteeStat{
			KomiteID:                cid,
			Komite:                  names[cid],
			Hearings:                len(hs),
			HearingsWithSubmissions: withSubs,
			Submissions:             totalSubs,
			DistinctOrganisations:   len(distinctOrgs),
			TopOrganisations:        aggregateHearingOrganisations(hs, 10),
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
