package server

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

// SnapshotDate is the cutoff the pages advertise ("Øyeblikksbilde:
// hendelser til og med <date>"). It was 2026-09-23 for the first version;
// it advanced to 2026-10-12 when the 2027 statsbudsjett (presented
// 2026-10-07) and the party programmes were added, to 2026-12-11 when
// verified October–December 2026 press releases and 2026 plenary floor
// speeches entered the dataset, and to 2026-12-12 with the December 2026
// Finansdebatten (9 parties) and November–December 2026 press releases.
// The 2026-12-14 cutoff includes the follow-up vote on Prisrådet for havbruk.
// An event dated after the cutoff would make the badge false, and
// TestNoEvidenceAfterSnapshotDate exists to enforce exactly that. Advancing
// the cutoff is the sanctioned way to add a newer observation; history is
// added, never rewritten in place.
const SnapshotDate = "2026-12-14"

// quizPayload is the full dataset the client-side quiz needs, serialized
// once at startup and embedded directly into index.html — no separate
// fetch, no API surface to version, no framework. The user's own answers
// never leave the browser (see web/static/js/quiz.js): only this
// read-only payload crosses the server boundary.
type quizPayload struct {
	SnapshotDate   string          `json:"snapshot_date"`
	Statements     []quizStatement `json:"statements"`
	Parties        []quizParty     `json:"parties"`
	EvidenceLegend []legendEntry   `json:"evidence_legend"`
	// Cells[statementID][partyID] — nil PartyPosition means "not coded
	// yet"; the client must render that as "ikke vurdert", never as 0.
	Cells map[string]map[string]scoring.Cell `json:"cells"`
}

type legendEntry struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

type quizStatement struct {
	ID              string `json:"id"`
	Number          int    `json:"number"`
	Text            string `json:"text"`
	ShortName       string `json:"short_name"`
	Dimension       string `json:"dimension"`
	PrimaryQuestion string `json:"primary_question"`
	// PracticalStakesEnig/Uenig are flattened from data.Statement's
	// optional PracticalStakes (nil for most statements) so quiz.js
	// never has to null-check a nested object — omitted from the JSON
	// entirely when there's nothing to show.
	PracticalStakesEnig  string `json:"practical_stakes_enig,omitempty"`
	PracticalStakesUenig string `json:"practical_stakes_uenig,omitempty"`
}

// partyReceipts carries verifiable money, transparency, and 2027 budget
// receipts for one party, derived live from the embedded datasets so /resultat
// can show each user's top matched parties against real figures.
type partyReceipts struct {
	FinanceYear      int    `json:"finance_year"`
	IncomeMill       string `json:"income_mill"`
	StateSharePct    int    `json:"state_share_pct"`
	ContribSharePct  int    `json:"contrib_share_pct"`
	LobbyVote        string `json:"lobby_vote"`
	Budget2027Label  string `json:"budget_2027_label"`
	Budget2027Change string `json:"budget_2027_change"`
}

type quizParty struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Short    string         `json:"short"`
	Receipts *partyReceipts `json:"receipts,omitempty"`
}

func buildPartyReceipts(
	ds *data.Dataset,
	partyID string,
	latestYear string,
	latestYearInt int,
	budgetFrames data.BudgetFrames2027,
	votedForRamme map[string]bool,
	partyCols map[string]bool,
	vedtattChange string,
) *partyReceipts {
	rec := &partyReceipts{}
	hasAny := false

	if latestYear != "" {
		if f, ok := data.FinanceFor(partyID, latestYear); ok && f.Income != nil {
			rec.FinanceYear = latestYearInt
			rec.IncomeMill = kronerMill(f.Income)
			if s := f.StateShare(); s >= 0 {
				rec.StateSharePct = int(math.Round(s))
			}
			if c := f.ContributionShare(); c >= 0 {
				rec.ContribSharePct = int(math.Round(c))
			}
			hasAny = true
		}
	}

	lobbyCell := scoring.ComputeCell(ds, "utsagn-01", partyID)
	if lobbyCell.PartyPosition != nil {
		switch {
		case *lobbyCell.PartyPosition > 0:
			rec.LobbyVote = "for"
			hasAny = true
		case *lobbyCell.PartyPosition < 0:
			rec.LobbyVote = "mot"
			hasAny = true
		}
	}

	if partyCols[partyID] {
		if val, ok := budgetFrames.Totals.Values[partyID]; ok {
			chg := formatMrdRounded(val.ChangeKr)
			spendKr, revKr := budget2027AreaSplit(budgetFrames, partyID)
			spendChg := formatMrdRounded(spendKr)
			revChg := formatMrdRounded(revKr)
			rec.Budget2027Change = chg + " mrd. kr"
			if votedForRamme[partyID] {
				rec.Budget2027Label = fmt.Sprintf("Eget alternativ (%s mrd. kr netto: %s utgifter, %s skatt/inntekter) · stemte for rammevedtaket", chg, spendChg, revChg)
			} else {
				rec.Budget2027Label = fmt.Sprintf("Eget alternativ (%s mrd. kr netto: %s utgifter, %s skatt/inntekter)", chg, spendChg, revChg)
			}
			hasAny = true
		}
	} else if votedForRamme[partyID] && vedtattChange != "" {
		rec.Budget2027Change = vedtattChange
		rec.Budget2027Label = fmt.Sprintf("Stemte for rammevedtaket (%s netto)", vedtattChange)
		hasAny = true
	}

	if !hasAny {
		return nil
	}
	return rec
}

func buildQuizPayload(ds *data.Dataset) quizPayload {
	p := quizPayload{
		SnapshotDate: SnapshotDate,
		EvidenceLegend: []legendEntry{
			{Label: "●●● Sterk", Text: "minst én kilde i klasse A: lov, offisielt voteringsresultat, budsjettvedtak, regnskap eller registerdata."},
			{Label: "●●○ Moderat", Text: "beste kilde er klasse B: primær institusjonell analyse (SSB, FFI, NSM, PST, NVE, Riksrevisjonen)."},
			{Label: "●○○ Svak", Text: "beste kilde er klasse C eller lavere: partiprogram, pressemelding, debatt eller sekundærkilde."},
			{Label: "○○○ Ingen kodet posisjon", Text: "kilder er listet, men ingen av dem koder et standpunkt. Vises som kontekst."},
			{Label: "Ingen evidens innhentet ennå", Text: "vi har ikke funnet noen kilde for denne cellen."},
		},
		Cells: make(map[string]map[string]scoring.Cell, len(ds.Statements)),
	}
	for _, s := range ds.Statements {
		qs := quizStatement{
			ID: s.ID, Number: s.Number, Text: s.Text, ShortName: s.ShortName,
			Dimension: s.Dimension, PrimaryQuestion: s.PrimaryQuestion,
		}
		if s.PracticalStakes != nil {
			qs.PracticalStakesEnig = s.PracticalStakes.Enig
			qs.PracticalStakesUenig = s.PracticalStakes.Uenig
		}
		p.Statements = append(p.Statements, qs)
		cells := make(map[string]scoring.Cell, len(ds.Parties))
		for _, party := range ds.Parties {
			cells[party.ID] = scoring.ComputeCell(ds, s.ID, party.ID)
		}
		p.Cells[s.ID] = cells
	}

	years := data.FinanceYears()
	latestYear := ""
	latestYearInt := 0
	if len(years) > 0 {
		latestYear = years[len(years)-1]
		latestYearInt, _ = strconv.Atoi(latestYear)
	}
	budgetFrames := data.BudgetFrames2027Data()
	votedForRamme := make(map[string]bool, len(budgetFrames.Vote.Parties))
	for _, vp := range budgetFrames.Vote.Parties {
		if vp.For > 0 {
			votedForRamme[vp.Party] = true
		}
	}
	partyCols := make(map[string]bool, len(budgetFrames.Columns))
	for _, col := range budgetFrames.Columns {
		if col.Kind == "party" && col.Party != "" {
			partyCols[col.Party] = true
		}
	}
	vedtattChange := ""
	if v, ok := budgetFrames.Totals.Values["vedtatt"]; ok {
		vedtattChange = formatMrdRounded(v.ChangeKr) + " mrd. kr"
	}

	for _, party := range ds.Parties {
		p.Parties = append(p.Parties, quizParty{
			ID:       party.ID,
			Name:     party.Name,
			Short:    party.Short,
			Receipts: buildPartyReceipts(ds, party.ID, latestYear, latestYearInt, budgetFrames, votedForRamme, partyCols, vedtattChange),
		})
	}
	return p
}

func (p quizPayload) MarshalIndent() ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

// statementPage is the server-rendered evidence-chain view for one
// statement: /utsagn/{number}. This is the memo's core deliverable — "en
// reproduserbar politisk hendelseslogg der enhver bruker kan åpne
// utsagnet og se" the full chain — rendered directly, not hidden behind
// client-side JS, so it's linkable and readable with no script at all.
type statementNeighbour struct {
	Number    int
	ShortName string
	Href      string
}

type statementPage struct {
	Meta                  pageMeta
	Statement             data.Statement
	SnapshotDate          string
	ExploreTopicHref      string
	ExploreReturnLabel    string
	Previous              *statementNeighbour
	Next                  *statementNeighbour
	TotalParties          int
	InstitutionalEvidence []evidenceView
	// DocumentedRows and UndocumentedRows split PartyRows in two so the
	// template can show documented parties up front and collapse the
	// undocumented ones behind a single disclosure, instead of nine
	// equally-weighted cards where most of them just repeat "ikke
	// vurdert" three times (2026-09-23 design review).
	DocumentedRows   []partyEvidenceRow
	UndocumentedRows []partyEvidenceRow
	// Chain is the evidence chain for this statement: which steps of
	// claim-to-outcome the site actually has a source for. Every step is
	// present, including the empty ones, because an empty step is a
	// finding — see chain.go.
	Chain       []chainStage
	ChainAny    bool
	ChainAbsent int
	// Theme is what each party says in this statement's own theme (its
	// dimension), with the points that name this statement marked. It
	// exists because the precise join is sparse on purpose: 59 of 316
	// points name a statement. The honest answer to "hva sier partiet
	// her" is therefore the theme, shown as the theme — not a promise
	// claim the point does not support. Empty for a statement whose
	// dimension has no programme points at all.
	// Bearing holds the linked points on their own: a point that names
	// THIS statement is the only one that may make a promise claim about
	// it, so it is shown open, above the theme. Theme holds everything
	// else — the same theme, no link — behind a disclosure, so the page
	// leads with the specific and keeps the general available.
	Bearing    []bearingPointView
	Theme      []themePartyView
	ThemeCount int
}

// bearingPointView is a programme point that names this exact statement.
type bearingPointView struct {
	Party data.Party
	Topic string
	Quote string
	Where string
}

// themePointView is one programme point that shares the statement's theme
// without naming it.
type themePointView struct {
	Topic string
	Quote string
	Where string
}

// themePartyView is one party's points in the statement's dimension.
type themePartyView struct {
	Party  data.Party
	Points []themePointView
}

// AnyPartyDocumented reports whether at least one party has any
// evidence at all (coded or not). When this is false, the template shows
// one compact "0 av N partier dokumentert" card instead of nine
// near-identical empty party cards.
func (p statementPage) AnyPartyDocumented() bool {
	return len(p.DocumentedRows) > 0
}

// CodedCount is how many parties have a coded position. It can be lower
// than len(DocumentedRows): a party can have a real source that still
// does not code a stance on this exact statement (utsagn-45, where the
// Innst. 464 S context is tier A but position: null). The page headline
// counts this, not rows with evidence, so "9 av 9" never appears next to
// two "Ikke vurdert" rows.
func (p statementPage) CodedCount() int {
	n := 0
	for _, r := range p.DocumentedRows {
		if r.Cell.PartyPosition != nil {
			n++
		}
	}
	return n
}

// SourcedOnlyCount is parties with evidence but no coded position.
func (p statementPage) SourcedOnlyCount() int {
	return len(p.DocumentedRows) - p.CodedCount()
}

type evidenceView struct {
	data.Evidence
	SourceTierLabel string
	// Window is the stored text around the quoted excerpt, when one exists.
	// It travels with the row rather than being looked up in the template so
	// a missing window is a nil pointer here, not a silent blank on the page.
	Window *data.SourceWindow
}

// withWindow attaches the archived source window for one evidence row,
// applying display-time cleanup without mutating the underlying archive.
func withWindow(e data.Evidence) evidenceView {
	v := evidenceView{Evidence: e, SourceTierLabel: sourceTierLabel(e.SourceTier)}
	if w, ok := data.SourceWindowFor(e.ID); ok {
		w.Text = cleanSourceWindowDisplay(w.Text)
		v.Window = &w
	}
	return v
}

type partyEvidenceRow struct {
	Party    data.Party
	Cell     scoring.Cell
	Evidence []evidenceView
}

func buildStatementPage(ds *data.Dataset, statement data.Statement) statementPage {
	all := ds.EvidenceForStatement(statement.ID)

	page := statementPage{Meta: statementMeta(statement), Statement: statement, SnapshotDate: SnapshotDate, TotalParties: len(ds.Parties)}
	page.ExploreTopicHref = "/utforsk?tema=" + url.QueryEscape(slugify(statement.Dimension)) + "#saker"
	page.ExploreReturnLabel = "Alle saker"
	for i, candidate := range ds.Statements {
		if candidate.ID != statement.ID {
			continue
		}
		if i > 0 {
			previous := ds.Statements[i-1]
			page.Previous = &statementNeighbour{
				Number: previous.Number, ShortName: previous.ShortName,
				Href: "/utsagn/" + strconv.Itoa(previous.Number),
			}
		}
		if i+1 < len(ds.Statements) {
			next := ds.Statements[i+1]
			page.Next = &statementNeighbour{
				Number: next.Number, ShortName: next.ShortName,
				Href: "/utsagn/" + strconv.Itoa(next.Number),
			}
		}
		break
	}
	page.Chain = buildChain(ds, statement.ID)
	page.ChainAny = chainHasAny(page.Chain)
	for _, s := range page.Chain {
		if s.Count == 0 {
			page.ChainAbsent++
		}
	}

	for _, e := range all {
		if !e.IsPartyEvidence() {
			page.InstitutionalEvidence = append(page.InstitutionalEvidence, withWindow(e))
		}
	}

	parties := make([]data.Party, len(ds.Parties))
	copy(parties, ds.Parties)
	sort.Slice(parties, func(i, j int) bool { return parties[i].Name < parties[j].Name })

	for _, party := range parties {
		var items []evidenceView
		for _, e := range all {
			if e.PartyID == party.ID {
				items = append(items, withWindow(e))
			}
		}
		// Newest dated item first, matching scoring.ComputeCell's newest-wins
		// rule, so the first coded item ($lead in statement.html.tmpl) is
		// always the exact source that determined PartyPosition.
		sort.SliceStable(items, func(i, j int) bool {
			di, dj := items[i].Date, items[j].Date
			if di != dj {
				return di > dj
			}
			return items[i].ID > items[j].ID
		})
		cell := scoring.ComputeCell(ds, statement.ID, party.ID)
		row := partyEvidenceRow{Party: party, Cell: cell, Evidence: items}
		if cell.HasEvidence() {
			page.DocumentedRows = append(page.DocumentedRows, row)
		} else {
			page.UndocumentedRows = append(page.UndocumentedRows, row)
		}
	}

	// Bearing comes from the links themselves, NOT from the dimension
	// scan: seven links cross dimensions on purpose, and building this
	// list from the theme would silently drop exactly those (the
	// dimension scan cannot see a point that lives in another one). Eye
	// on it: a test that only checks utsagn-01 cannot catch this, because
	// there the two sets coincide.
	bearingKeys := map[string]bool{}
	for _, ref := range ds.ProgramPointsForStatement(statement.ID) {
		party, ok := ds.Party(ref.PartyID)
		if !ok {
			continue
		}
		page.Bearing = append(page.Bearing, bearingPointView{
			Party: party, Topic: ref.Point.Topic, Quote: ref.Point.Quote, Where: ref.Point.Where,
		})
		bearingKeys[ref.PartyID+"\x00"+ref.Point.Topic] = true
	}

	for _, party := range parties {
		pts := ds.ProgramPointsForDimension(party.ID, statement.Dimension)
		if len(pts) == 0 {
			continue
		}
		row := themePartyView{Party: party}
		for _, pt := range pts {
			if bearingKeys[party.ID+"\x00"+pt.Topic] {
				continue // already shown open above; not repeated below
			}
			row.Points = append(row.Points, themePointView{
				Topic: pt.Topic, Quote: pt.Quote, Where: pt.Where,
			})
			page.ThemeCount++
		}
		if len(row.Points) > 0 {
			page.Theme = append(page.Theme, row)
		}
	}

	return page
}

func sourceTierLabel(tier string) string {
	labels := map[string]string{
		"A": "A — primær og autoritativ (lov, offisielt voteringsresultat, regnskap, registerdata)",
		"B": "B — primær institusjonell analyse (SSB, FFI, NSM, PST, NVE, Riksrevisjonen)",
		"C": "C — aktørens egen publisering (program, pressemelding)",
		"D": "D — verifisert sekundærkilde (etablert presse/forskning)",
		"E": "E — OSINT-lead, ennå ikke verifisert",
	}
	if l, ok := labels[tier]; ok {
		return l
	}
	return tier
}
