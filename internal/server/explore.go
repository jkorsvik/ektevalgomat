package server

import (
	"fmt"
	"strings"
	"sync"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

// The Utforsk pages answer different reader questions; they are not chapters in
// a course. This file defines the question/source/gap contract at the top of each
// page and the related questions at the bottom. The /utforsk hub groups the same
// pages by reader intent, so nobody has to follow nine pages in a fixed order.
//
// The contract is derived from the artefacts rather than typed, so it cannot drift
// away from the data the page itself is drawing. Tests cover every menu page and
// prove that the hub and related-question links actually render.

// exploreStep is one page's public explanation.
type exploreStep struct {
	Href     string
	Label    string
	Question string
	Source   string
	Missing  string
	// Related contains the other pages that answer the same broad reader
	// question. It is deliberately not a single prescribed next step.
	Related []exploreStep
}

// explorePages is the set of analysis pages, in menu order.
var explorePages = []exploreStep{
	{
		Href:     "/sammenlign",
		Label:    "Sammenlign partier",
		Question: "Hvordan står to valgfrie partier mot hverandre i voteringer, utsagn, budsjett, partipenger og åpenhet?",
	},
	{
		Href:     "/sagt-og-stemt",
		Label:    "Sagt mot stemt",
		Question: "Hvordan står partienes egne ord fra program og sal opp mot det de faktisk stemte i Stortinget?",
	},
	{
		Href:     "/kart",
		Label:    "Kartet",
		Question: "Hvor enige er partiene, utsagn for utsagn?",
	},
	{
		Href:     "/rommet",
		Label:    "Uenigheter",
		Question: "Hvilke konkrete saker er partiene uenige om, og hvor langt fra hverandre står de?",
	},
	{
		Href:     "/stemmer",
		Label:    "Stemmemønster",
		Question: "Hvilke partier stemmer sammen i salen, og hvilke gjør det ikke?",
	},
	{
		Href:     "/tidslinje",
		Label:    "År for år",
		Question: "Når i tid ligger kildene vi bygger på?",
	},
	{
		Href:     "/personer",
		Label:    "Personer",
		Question: "Hvem sitter på hvilke verv, i hvilke komiteer, og hvordan stemmer de?",
	},
	{
		Href:     "/na",
		Label:    "Hva skjer nå",
		Question: "Hvilke delte voteringer, partiavvik, forslag, spørsmål, kontrollrapporter og vervendringer skjedde sist i 2026–2027?",
	},
	{
		Href:     "/makt",
		Label:    "Makt",
		Question: "Hvem har makt til å bestemme, og hvor mange er de?",
	},
	{
		Href:     "/folg-pengene",
		Label:    "Følg pengene",
		Question: "Hvordan henger partifinansiering, verv, voteringer og statsbudsjettet sammen på tvers av ni partier?",
	},
	{
		Href:     "/lobby",
		Label:    "Møter",
		Question: "Hvem har møtt hvem, om hva og når, ifølge partienes egne lobbyregistre?",
	},
	{
		Href:     "/budsjett",
		Label:    "Budsjettet",
		Question: "Hva vil partiene bruke penger på?",
	},
	{
		Href:     "/penger",
		Label:    "Penger",
		Question: "Hvor kommer partienes penger fra?",
	},
	{
		Href:     "/eierskap",
		Label:    "Eierskap",
		Question: "Hva eier staten, og i hvilke næringer?",
	},
}

var (
	exploreCacheOnce     sync.Once
	exploreInfoCache     map[string]exploreStep
	exploreMenuCache     []exploreHubGroup
	exploreDropdownCache []exploreHubGroup
)

// initExploreCache derives every explore page's source/gap contract, related
// pages, and menu groups once from the read-only dataset instead of rescanning
// the dataset on every HTML page render.
func initExploreCache() {
	exploreCacheOnce.Do(func() {
		base := make(map[string]exploreStep, len(explorePages))
		for _, candidate := range explorePages {
			candidate.Source = exploreSource(candidate.Href)
			candidate.Missing = exploreGap(candidate.Href)
			base[candidate.Href] = candidate
		}

		info := make(map[string]exploreStep, len(explorePages))
		for _, candidate := range explorePages {
			step := base[candidate.Href]
			for _, definition := range exploreGroupDefinitions {
				inGroup := false
				for _, member := range definition.Hrefs {
					if member == candidate.Href {
						inGroup = true
						break
					}
				}
				if !inGroup {
					continue
				}
				for _, member := range definition.Hrefs {
					if member == candidate.Href {
						continue
					}
					if rel, ok := base[member]; ok {
						step.Related = append(step.Related, rel)
					}
				}
			}
			info[candidate.Href] = step
		}

		groups := make([]exploreHubGroup, 0, len(exploreGroupDefinitions))
		dropdown := make([]exploreHubGroup, 0, len(exploreGroupDefinitions))
		for _, definition := range exploreGroupDefinitions {
			group := exploreHubGroup{
				ID: definition.ID, Title: definition.Title, Description: definition.Description,
			}
			dropGroup := exploreHubGroup{
				ID: definition.ID, Title: definition.Title, Description: definition.Description,
			}
			for _, href := range definition.Hrefs {
				group.Steps = append(group.Steps, info[href])
				if isExplorePath(href) {
					dropGroup.Steps = append(dropGroup.Steps, info[href])
				}
			}
			groups = append(groups, group)
			dropdown = append(dropdown, dropGroup)
		}

		exploreInfoCache = info
		exploreMenuCache = groups
		exploreDropdownCache = dropdown
	})
}

// exploreInfo returns a page's precomputed contract and the related pages in
// its reader group. Related pages are built without recursion: they need their
// own contract, but not another copy of their own related list.
func exploreInfo(href string) exploreStep {
	initExploreCache()
	return exploreInfoCache[href]
}

// exploreSource states, in one line, what the page draws on.
func exploreSource(href string) string {
	total, withQuote := quoteCounts(data.Store)
	pv := data.PersonVoteSummary()
	ci := data.CommitteeSummary()
	switch href {
	case "/sammenlign":
		return fmt.Sprintf("%s voteringer, %d utsagn, SSB tabell 11233, statsbudsjettet for %d (Innst. 2 S) og %s representanter i Stortingets vervregister.",
			thousands(len(data.Votes())), len(data.Store.Statements),
			data.BudgetFrames2027Data().Year,
			thousands(len(data.People())))
	case "/sagt-og-stemt":
		vm := buildSagtStemtView(data.Store, SnapshotDate)
		return fmt.Sprintf("%s dokumenterte sammenligninger på tvers av alle %d partier: ordrette programsitater og innlegg side om side med offisielle stortingsvedtak og voteringer.",
			thousands(vm.TotalRows), vm.PartyCount)
	case "/kart", "/rommet":
		return fmt.Sprintf("%s påstander om %s partier, hver med en kilde. %s av dem har et ordrett sitat lagret.",
			thousands(total), thousands(len(data.Store.Parties)), thousands(withQuote))
	case "/stemmer":
		return fmt.Sprintf("%s voteringer. %s av divisjonene oppgir stemmen til hver representant.",
			thousands(len(data.Votes())), thousands(pv.DivisionsWithRows))
	case "/tidslinje":
		return fmt.Sprintf("Datoene på de %s påstandene og %s voteringene, ikke datoene de ble publisert.",
			thousands(len(data.Store.Evidence)), thousands(len(data.Votes())))
	case "/personer":
		return fmt.Sprintf("%s representanter med %s daterte roller, %s og %s navngitte stemmer.",
			thousands(len(data.People())), thousands(countRoles()),
			pluralNO(ci.Counts["memberships"], "komitéplass", "komitéplasser"),
			thousands(pv.RepresentativeRows))
	case "/na":
		props2627 := len(data.ProposalsForSession("2026-2027"))
		qs := data.QuestionsSummary()
		audits := data.AuditReports()
		return formatExploreNaSource(props2627, qs.Counts.Questions, len(audits))
	case "/makt":
		return fmt.Sprintf("Stortingssalen (%s representanter fra %s) og regjeringsapparatet: %s statsråd, %s partier, saker i %s og høringer i %s.",
			thousands(len(data.People())), data.StortingSession(), thousands(countPost("statsrad")),
			thousands(len(data.Store.Parties)), strings.Join(data.ProposalSessions(), " og "),
			data.HearingsSummary().Session)
	case "/folg-pengene":
		return fmt.Sprintf("SSB tabell 11233, %s representanter, %s voteringer, statsbudsjettet for %d (Innst. 2 S) og statens eieroversikt (%d selskaper).",
			thousands(len(data.People())), thousands(len(data.Votes())), data.BudgetFrames2027Data().Year, data.SummariseOwnership().Companies)
	case "/lobby":
		return fmt.Sprintf("%s møter fra Rødt og MDGs egne offentlige registre, hentet %s.",
			thousands(len(data.Lobby().Meetings)), data.Lobby().GeneratedAt)
	case "/budsjett":
		return "Partienes egne budsjettforslag og regjeringens forslag, per departement."
	case "/penger":
		return "SSB tabell 11233 (statlig støtte og bidrag per givertype og parti) og Partiloven-registrerte bidrag for sentralleddet og fylkes-, lokal- og ungdomslag (partifinansiering.no)."
	case "/eierskap":
		return "Statens eierposter per departement og næring, fra regjeringens eierrapport og Brønnøysundregistrene."
	}
	return ""
}

// exploreGap names what the page cannot show. A page that stays silent about its
// own limits reads as complete.
func exploreGap(href string) string {
	total, withQuote := quoteCounts(data.Store)
	without := total - withQuote
	pv := data.PersonVoteSummary()
	ci := data.CommitteeSummary()
	switch href {
	case "/sammenlign":
		return "Sammenligningen viser bare registrerte kilder: tre partier (Ap, Sp, R) hadde ikke eget enkeltpartibudsjett i tabell 3.2 og vises mot det vedtatte rammevedtaket de stemte for, og utsagn uten kodet posisjon for begge partier telles utenfor."
	case "/sagt-og-stemt":
		return "Et programpunkt er ikke en numerisk stemme, og bare utsagn med både dokumentert ord og offisielle stortingsvedtak eller voteringer vises her."
	case "/kart", "/rommet":
		return fmt.Sprintf("%s påstander har ingen lagret sitat, og en posisjon uten sitat kan ikke etterprøves uten å åpne kilden selv.",
			thousands(without))
	case "/stemmer":
		return fmt.Sprintf("%s av %s divisjoner er tomme hos kilden selv, så de sier ingenting om hvem som stemte hva.",
			thousands(pv.DivisionsChecked-pv.DivisionsWithRows), thousands(pv.DivisionsChecked))
	case "/tidslinje":
		return "En påstand kan mangle dato. Da teller den ikke som et år, uansett hvor god kilden er."
	case "/personer":
		if len(ci.Unpublished) > 0 {
			return fmt.Sprintf("%d organer har ingen publisert medlemsliste, så noen representanter står uten komitéplass her.",
				len(ci.Unpublished))
		}
		return "Komitéplass er et øyeblikksbilde uten start- eller sluttdato."
	case "/na":
		hs := data.HearingsSummary()
		return formatExploreNaGap(SnapshotDate, hs.HearingsHTTP500NoData)
	case "/makt":
		hs := data.HearingsSummary()
		return formatExploreMaktGap(hs.HearingsHTTP500NoData)
	case "/folg-pengene":
		return "Norge har ingen offentlig logg over lobbyvirksomhet — hvem som betaler for å påvirke statsråder og stortingskomiteer er ikke synlig i åpne registre."
	case "/lobby":
		return "Bare Rødt og MDG har publisert disse registrene. De er selvrapporterte, og MDG bruker ofte uke og fornavn. Andre partier og andre møter kan mangle."
	case "/budsjett":
		return "Rammevedtaket for 2027 ble vedtatt 7. desember 2026 (52–49), mens fagkomiteenes innstillinger (Innst. 3 S–16 S) og endelig saldering gjenstår; partienes detaljerte postforslag under gjelder 2025–2026."
	case "/penger":
		donorYears := data.RegisterDonorYears()
		span := "2024–2025"
		if len(donorYears) >= 2 {
			span = donorYears[len(donorYears)-1] + "–" + donorYears[0]
		} else if len(donorYears) == 1 {
			span = donorYears[0]
		}
		return fmt.Sprintf("Navngitte enkeltgivere til sentralleddet (%s) vises over lovens terskel, og fylkes-/lokallag samt ungdomspartier vises som nivåsummer og tverrgående treff; bidrag under terskelen er ikke offentlige.", span)
	case "/eierskap":
		return "En eierpost sier ikke hvordan selskapet styres i praksis."
	}
	return ""
}

// pluralNO formats a count with Norwegian singular ("1 komitéplass") or plural
// ("183 komitéplasser") noun inflection.
func pluralNO(n int, singular, plural string) string {
	if n == 1 {
		return thousands(n) + " " + singular
	}
	return thousands(n) + " " + plural
}

func formatExploreNaSource(props, questions, audits int) string {
	return fmt.Sprintf("Stortinget 2026–2027: delte voteringer, partiavvik, %s, %s, %s og vervendringer.",
		pluralNO(props, "nytt forslag", "nye forslag"),
		pluralNO(questions, "skriftlig spørsmål", "skriftlige spørsmål"),
		pluralNO(audits, "kontrollrapport", "kontrollrapporter"))
}

func formatExploreNaGap(snapshotDate string, http500 int) string {
	return fmt.Sprintf("Viser registrerte hendelser til og med %s. %s mangler skriftlig innspillsliste hos Stortinget (HTTP 500), og eldre revisjonsrapporter krever søk hos kilden.",
		snapshotDate, pluralNO(http500, "komitéhøring", "komitéhøringer"))
}

func formatExploreMaktGap(http500 int) string {
	return fmt.Sprintf("Antall seter sier ingenting om hva makten faktisk brukes til, og %s mangler skriftlig innspillsliste hos Stortinget (HTTP 500).",
		pluralNO(http500, "komitéhøring", "komitéhøringer"))
}

// countRoles is the number of dated roles across all person records.
func countRoles() int {
	n := 0
	for _, p := range data.People() {
		n += len(p.Roles)
	}
	return n
}

// countPost counts roles of one kind, such as statsrad.
func countPost(kind string) int {
	n := 0
	for _, p := range data.People() {
		for _, r := range p.Roles {
			if r.Role == kind {
				n++
			}
		}
	}
	return n
}
