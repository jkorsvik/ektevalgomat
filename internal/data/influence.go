package data

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// InfluenceDisclaimer states the factual boundary of cross-register overlaps:
// public registers document connections across money, hearings, and roles,
// never improper influence or conflict-of-interest rulings.
const InfluenceDisclaimer = "Sammenstillingen viser dokumenterte sammenfall på tvers av offentlige registre (partifinansieringsregisteret, Stortingets åpne høringer og stortingsrepresentantenes registrerte verv og selskapsinteresser). Et slikt sammenfall dokumenterer offentlig registrert tilknytning — ikke utilbørlig påvirkning, habilitetsbrudd eller årsakssammenheng."

// DonorPartyAmount records statutory contributions from one organisation to one
// canonical party, separating central-party and regional/local/youth amounts.
type DonorPartyAmount struct {
	PartyID             string
	Amount              int64
	CentralAmount       int64
	RegionalLocalAmount int64
}

// DonorHearingOverlap represents an organisation that appears in both the
// Partiloven donor register (2024–2025) and Stortinget committee hearings (2026–2027).
type DonorHearingOverlap struct {
	OrgName        string
	NormalizedName string
	DonorParties   []DonorPartyAmount
	TotalDonated   int64
	CentralDonated int64
	DonorYears     []string
	DonorLevels    []string
	IncludesLocal  bool
	HearingCount   int
	WrittenCount   int
	OralCount      int
	Committees     []string
}

// PersonRegisterMatch represents a documented factual match between a sitting
// MP's registered role/company interest and statutory party donors and/or
// Stortinget committee hearing participants.
type PersonRegisterMatch struct {
	PersonID         string
	PersonName       string
	PartyID          string
	Role             string
	Post             string
	OrgName          string
	NormalizedName   string
	MatchedDonor     bool
	DonorParties     []DonorPartyAmount
	TotalDonated     int64
	DonorYears       []string
	DonorLevels      []string
	MatchedHearing   bool
	HearingCount     int
	WrittenCount     int
	OralCount        int
	Committees       []string
	PersonCommittees []string
	SharedCommittees []string
	SameCommittee    bool
}

// CrossRegisterSummary summarizes deterministic overlaps across the embedded datasets.
type CrossRegisterSummary struct {
	DonorHearingOverlapCount int
	PersonMatchCount         int
	SameCommitteeMatchCount  int
	PersonCountWithMatches   int
	Disclaimer               string
}

func isShortAcronymToken(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	n := utf8.RuneCountInString(s)
	if n < 2 || n > 8 {
		return false
	}
	hasLetter := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			hasLetter = true
			if unicode.IsLower(r) {
				return false
			}
			continue
		}
		if unicode.IsDigit(r) || r == '-' || r == '/' {
			continue
		}
		return false
	}
	return hasLetter
}

// normalizeInfluenceOrgName performs conservative deterministic normalisation:
// whitespace collapsing, stripping one unambiguous trailing acronym such as
// " (LO)" or ", LO" when the preceding organisation name has at least 6 runes,
// and Unicode case-folding. Short acronyms ("LO", "AS", "R") and partial words
// are never expanded or substring-matched.
func normalizeInfluenceOrgName(raw string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" {
		return ""
	}
	if strings.HasSuffix(s, ")") {
		if openIdx := strings.LastIndex(s, " ("); openIdx > 0 {
			prefix := strings.TrimSpace(s[:openIdx])
			inner := strings.TrimSpace(s[openIdx+2 : len(s)-1])
			if utf8.RuneCountInString(prefix) >= 6 && isShortAcronymToken(inner) {
				s = prefix
			}
		}
	}
	if commaIdx := strings.LastIndex(s, ","); commaIdx > 0 {
		prefix := strings.TrimSpace(s[:commaIdx])
		suffix := strings.TrimSpace(s[commaIdx+1:])
		if utf8.RuneCountInString(prefix) >= 6 && isShortAcronymToken(suffix) {
			s = prefix
		}
	}
	return strings.ToLower(s)
}

type influenceDonorAgg struct {
	displayName    string
	displayMixed   bool
	displayCount   int
	partyTotals    map[string]*DonorPartyAmount
	totalDonated   int64
	centralDonated int64
	years          map[string]bool
	levels         map[string]bool
	includesLocal  bool
}

type influenceHearingAgg struct {
	displayName  string
	displayMixed bool
	displayCount int
	hearings     map[int]bool
	writtenCount int
	oralCount    int
	committees   map[string]bool
}

func chooseDisplayName(curName string, curMixed bool, curCount int, cand string, candCount int) (string, bool, int) {
	candMixed := !isAllCapsOrg(cand)
	if curName == "" ||
		(candMixed != curMixed && candMixed) ||
		(candMixed == curMixed && candCount > curCount) ||
		(candMixed == curMixed && candCount == curCount && cand < curName) {
		return cand, candMixed, candCount
	}
	return curName, curMixed, curCount
}

func indexDonorsByOrg(includeLocalLevels bool) map[string]*influenceDonorAgg {
	const centralLevel = "Sentral partiorganisasjon"
	source := financeIndexDoc.Register.CentralDonors
	if includeLocalLevels {
		source = financeIndexDoc.Register.AllLevelDonors
	}

	type variantKey struct {
		norm string
		disp string
	}
	variantCounts := map[variantKey]int{}
	byNorm := map[string]*influenceDonorAgg{}

	for _, d := range source {
		if d.PartyID == "" || d.Amount <= 0 {
			continue
		}
		disp := strings.Join(strings.Fields(strings.TrimSpace(d.ContributorName)), " ")
		norm := normalizeInfluenceOrgName(disp)
		if norm == "" {
			continue
		}
		vk := variantKey{norm: norm, disp: disp}
		variantCounts[vk]++

		agg := byNorm[norm]
		if agg == nil {
			agg = &influenceDonorAgg{
				partyTotals: map[string]*DonorPartyAmount{},
				years:       map[string]bool{},
				levels:      map[string]bool{},
			}
			byNorm[norm] = agg
		}
		dp := agg.partyTotals[d.PartyID]
		if dp == nil {
			dp = &DonorPartyAmount{PartyID: d.PartyID}
			agg.partyTotals[d.PartyID] = dp
		}
		dp.Amount += d.Amount
		agg.totalDonated += d.Amount
		if d.PartyLevel == centralLevel {
			dp.CentralAmount += d.Amount
			agg.centralDonated += d.Amount
		} else {
			dp.RegionalLocalAmount += d.Amount
			agg.includesLocal = true
		}
		if d.Year != "" {
			agg.years[d.Year] = true
		}
		if d.PartyLevel != "" {
			agg.levels[d.PartyLevel] = true
		}
	}

	for vk, cnt := range variantCounts {
		agg := byNorm[vk.norm]
		agg.displayName, agg.displayMixed, agg.displayCount = chooseDisplayName(
			agg.displayName, agg.displayMixed, agg.displayCount, vk.disp, cnt,
		)
	}
	return byNorm
}

func indexHearingsByOrg() map[string]*influenceHearingAgg {
	type variantKey struct {
		norm string
		disp string
	}
	variantCounts := map[variantKey]int{}
	byNorm := map[string]*influenceHearingAgg{}

	add := func(hid int, komiteID, rawOrg string, isOral bool) {
		disp := strings.Join(strings.Fields(strings.TrimSpace(rawOrg)), " ")
		norm := normalizeInfluenceOrgName(disp)
		if norm == "" {
			return
		}
		vk := variantKey{norm: norm, disp: disp}
		variantCounts[vk]++

		agg := byNorm[norm]
		if agg == nil {
			agg = &influenceHearingAgg{
				hearings:   map[int]bool{},
				committees: map[string]bool{},
			}
			byNorm[norm] = agg
		}
		agg.hearings[hid] = true
		if isOral {
			agg.oralCount++
		} else {
			agg.writtenCount++
		}
		if komiteID != "" {
			agg.committees[komiteID] = true
		}
	}

	for _, h := range hearingsIndexDoc.Hearings {
		for _, s := range h.Organisasjoner {
			add(h.HearingID, h.KomiteID, s.Organisation, false)
		}
		for _, o := range h.OralOrganisations {
			add(h.HearingID, h.KomiteID, o.Organisation, true)
		}
	}

	for vk, cnt := range variantCounts {
		agg := byNorm[vk.norm]
		agg.displayName, agg.displayMixed, agg.displayCount = chooseDisplayName(
			agg.displayName, agg.displayMixed, agg.displayCount, vk.disp, cnt,
		)
	}
	return byNorm
}

func sortedPartyAmounts(m map[string]*DonorPartyAmount) []DonorPartyAmount {
	out := make([]DonorPartyAmount, 0, len(m))
	for _, dp := range m {
		out = append(out, *dp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Amount != out[j].Amount {
			return out[i].Amount > out[j].Amount
		}
		return out[i].PartyID < out[j].PartyID
	})
	return out
}

func sortedMapKeys(m map[string]bool, reverse bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	if reverse {
		sort.Sort(sort.Reverse(sort.StringSlice(out)))
	} else {
		sort.Strings(out)
	}
	return out
}

// DonorHearingOverlaps returns organisations present in both the Partiloven
// statutory donor register (all levels, 2024–2025) and 2026–2027 Stortinget
// committee hearings (written or oral), ordered deterministically.
func DonorHearingOverlaps() []DonorHearingOverlap {
	return DonorHearingOverlapsWithOptions(true)
}

// DonorHearingOverlapsWithOptions returns donor-hearing overlaps using either
// all statutory party levels (includeLocalLevels=true) or central-only donors.
func DonorHearingOverlapsWithOptions(includeLocalLevels bool) []DonorHearingOverlap {
	donors := indexDonorsByOrg(includeLocalLevels)
	hearings := indexHearingsByOrg()

	var out []DonorHearingOverlap
	for norm, da := range donors {
		ha, ok := hearings[norm]
		if !ok {
			continue
		}
		name, mixed, cnt := chooseDisplayName("", false, 0, da.displayName, da.displayCount)
		name, _, _ = chooseDisplayName(name, mixed, cnt, ha.displayName, ha.displayCount)

		out = append(out, DonorHearingOverlap{
			OrgName:        name,
			NormalizedName: norm,
			DonorParties:   sortedPartyAmounts(da.partyTotals),
			TotalDonated:   da.totalDonated,
			CentralDonated: da.centralDonated,
			DonorYears:     sortedMapKeys(da.years, true),
			DonorLevels:    sortedMapKeys(da.levels, false),
			IncludesLocal:  da.includesLocal,
			HearingCount:   len(ha.hearings),
			WrittenCount:   ha.writtenCount,
			OralCount:      ha.oralCount,
			Committees:     sortedMapKeys(ha.committees, false),
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalDonated != out[j].TotalDonated {
			return out[i].TotalDonated > out[j].TotalDonated
		}
		if out[i].HearingCount != out[j].HearingCount {
			return out[i].HearingCount > out[j].HearingCount
		}
		if out[i].OrgName != out[j].OrgName {
			return out[i].OrgName < out[j].OrgName
		}
		return out[i].NormalizedName < out[j].NormalizedName
	})
	return out
}

func matchesForPerson(p Person, donors map[string]*influenceDonorAgg, hearings map[string]*influenceHearingAgg) []PersonRegisterMatch {
	seats := CommitteesForPerson(p.ID)
	personCommsSet := map[string]bool{}
	for _, s := range seats {
		if s.CommitteeID != "" {
			personCommsSet[s.CommitteeID] = true
		}
	}
	personComms := sortedMapKeys(personCommsSet, false)

	type dedupKey struct {
		role string
		norm string
	}
	seen := map[dedupKey]bool{}
	var out []PersonRegisterMatch

	for _, r := range p.Roles {
		if r.Role == "stortingsrepresentant" {
			continue
		}
		norm := normalizeInfluenceOrgName(r.Organisation)
		if norm == "" {
			continue
		}
		dk := dedupKey{role: r.Role, norm: norm}
		if seen[dk] {
			continue
		}

		da, hasDonor := donors[norm]
		ha, hasHearing := hearings[norm]
		if !hasDonor && !hasHearing {
			continue
		}
		seen[dk] = true

		m := PersonRegisterMatch{
			PersonID:         p.ID,
			PersonName:       p.Name,
			PartyID:          p.PartyID,
			Role:             r.Role,
			Post:             strings.TrimSpace(r.Post),
			OrgName:          strings.Join(strings.Fields(strings.TrimSpace(r.Organisation)), " "),
			NormalizedName:   norm,
			MatchedDonor:     hasDonor,
			MatchedHearing:   hasHearing,
			PersonCommittees: append([]string(nil), personComms...),
		}
		if hasDonor {
			m.DonorParties = sortedPartyAmounts(da.partyTotals)
			m.TotalDonated = da.totalDonated
			m.DonorYears = sortedMapKeys(da.years, true)
			m.DonorLevels = sortedMapKeys(da.levels, false)
		}
		if hasHearing {
			m.HearingCount = len(ha.hearings)
			m.WrittenCount = ha.writtenCount
			m.OralCount = ha.oralCount
			m.Committees = sortedMapKeys(ha.committees, false)
			var shared []string
			for _, cid := range m.Committees {
				if personCommsSet[cid] {
					shared = append(shared, cid)
				}
			}
			m.SharedCommittees = shared
			m.SameCommittee = len(shared) > 0
		}
		out = append(out, m)
	}

	sortPersonMatches(out)
	return out
}

func sortPersonMatches(matches []PersonRegisterMatch) {
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].SameCommittee != matches[j].SameCommittee {
			return matches[i].SameCommittee
		}
		bothI := matches[i].MatchedDonor && matches[i].MatchedHearing
		bothJ := matches[j].MatchedDonor && matches[j].MatchedHearing
		if bothI != bothJ {
			return bothI
		}
		if matches[i].TotalDonated != matches[j].TotalDonated {
			return matches[i].TotalDonated > matches[j].TotalDonated
		}
		if matches[i].HearingCount != matches[j].HearingCount {
			return matches[i].HearingCount > matches[j].HearingCount
		}
		if matches[i].PersonID != matches[j].PersonID {
			return matches[i].PersonID < matches[j].PersonID
		}
		if matches[i].OrgName != matches[j].OrgName {
			return matches[i].OrgName < matches[j].OrgName
		}
		return matches[i].Role < matches[j].Role
	})
}

// PersonCrossRegisterMatches returns exact documented overlaps between an MP's
// declared roles/company interests and (a) statutory party donors (2024–2025,
// all levels) or (b) 2026–2027 Stortinget committee hearing participants.
func PersonCrossRegisterMatches(personID string) []PersonRegisterMatch {
	if personID == "" {
		return nil
	}
	p, ok := PersonByID(personID)
	if !ok {
		return nil
	}
	donors := indexDonorsByOrg(true)
	hearings := indexHearingsByOrg()
	return matchesForPerson(p, donors, hearings)
}

// AllPersonCrossRegisterMatches returns all documented MP cross-register matches
// across all sitting representatives, ordered deterministically (SameCommittee
// first, then both donor+hearing, then donated amount, then hearing count).
func AllPersonCrossRegisterMatches() []PersonRegisterMatch {
	donors := indexDonorsByOrg(true)
	hearings := indexHearingsByOrg()
	var out []PersonRegisterMatch
	for _, p := range People() {
		out = append(out, matchesForPerson(p, donors, hearings)...)
	}
	sortPersonMatches(out)
	return out
}

// NotableCrossRegisterSummary returns headline counts across the deterministic
// cross-register joins together with the neutral InfluenceDisclaimer.
func NotableCrossRegisterSummary() CrossRegisterSummary {
	overlaps := DonorHearingOverlaps()
	matches := AllPersonCrossRegisterMatches()
	sameComm := 0
	people := map[string]bool{}
	for _, m := range matches {
		people[m.PersonID] = true
		if m.SameCommittee {
			sameComm++
		}
	}
	return CrossRegisterSummary{
		DonorHearingOverlapCount: len(overlaps),
		PersonMatchCount:         len(matches),
		SameCommitteeMatchCount:  sameComm,
		PersonCountWithMatches:   len(people),
		Disclaimer:               InfluenceDisclaimer,
	}
}
