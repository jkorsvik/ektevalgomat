package server

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

const (
	sagtStemtStatusUlik   = "ulik"
	sagtStemtStatusSamme  = "samme"
	sagtStemtStatusKoblet = "koblet"
)

// sagtStemtRow pairs one party's documented words on a statement (from its
// 2025-2029 programme and/or Tier-C/speech evidence) with its official Tier-A
// parliamentary action on the same statement, plus a factual context note
// derived strictly from scoring.ComputeCell.
type sagtStemtRow struct {
	StatementID     string
	StatementNumber int
	StatementShort  string
	StatementText   string
	Dimension       string
	StatementHref   string

	PartyID    string
	PartyShort string
	PartyName  string

	// Column 1: Hva partiet sa
	WordQuote         string
	WordIsVerbatim    bool
	WordSourceKind    string
	WordTopic         string
	WordWhere         string
	WordSourceName    string
	WordSourceURL     string
	WordPositionWord  string
	WordPositionLabel string
	HasCodedWord      bool

	// Column 2: Hva partiet stemte / gjorde i Stortinget
	ActionDate          string
	ActionType          string
	ActionSummary       string
	ActionExcerpt       string
	ActionPositionWord  string
	ActionPositionLabel string
	ActionSourceName    string
	ActionSourceURL     string
	ActionCount         int

	// Column 3: Kontekst
	Status            string
	StatusLabel       string
	CellPositionText  string
	CellEvidensstyrke string
	CellKonsistens    string
	ContextNote       string
}

// sagtStemtPartySummary holds symmetrical per-party comparison counts across
// all nine Storting parties.
type sagtStemtPartySummary struct {
	ID     string
	Short  string
	Name   string
	Total  int
	Ulik   int
	Samme  int
	Koblet int
}

// sagtStemtView is the precomputed, live-data-driven view model for /sagt-og-stemt.
type sagtStemtView struct {
	Meta           pageMeta
	SnapshotDate   string
	PartyCount     int
	StatementCount int
	TotalRows      int
	ShownCount     int
	UlikTotal      int
	SammeTotal     int
	KobletTotal    int
	SelectedParty  string
	SelectedStatus string
	Filtered       bool
	PartySummaries []sagtStemtPartySummary
	Rows           []sagtStemtRow
	CodedRows      []sagtStemtRow
	KobletRows     []sagtStemtRow
}

var wordEvidenceTypes = map[string]bool{
	"partiprogram":   true,
	"pressemelding":  true,
	"plenumsinnlegg": true,
	"uttalelse":      true,
	"sosiale_medier": true,
}

func isWordEvidence(e data.Evidence) bool {
	return e.SourceTier == "C" || wordEvidenceTypes[e.EvidenceType]
}

// samePositionDirection reports whether two coded positions share the same
// sign/direction (both positive, both negative, or both neutral 0).
func samePositionDirection(a, b *int) bool {
	if a == nil || b == nil {
		return false
	}
	return (*a > 0 && *b > 0) || (*a < 0 && *b < 0) || (*a == 0 && *b == 0)
}

// oppositePositionDirection reports whether two coded positions point in
// genuinely opposite directions (one strictly positive, the other strictly
// negative). A neutral/open position (0) is never treated as opposite.
func oppositePositionDirection(a, b *int) bool {
	if a == nil || b == nil {
		return false
	}
	return (*a > 0 && *b < 0) || (*a < 0 && *b > 0)
}

// hasOuterQuotePair reports whether s is wrapped in a single outer pair of
// open/close delimiters (as opposed to two separate quoted phrases like
// «A» og «B»).
func hasOuterQuotePair(s, open, close string) bool {
	if !strings.HasPrefix(s, open) || !strings.HasSuffix(s, close) {
		return false
	}
	if len(s) < len(open)+len(close) {
		return false
	}
	inner := s[len(open) : len(s)-len(close)]
	if open == close {
		return !strings.Contains(inner, open)
	}
	depth := 0
	for i := 0; i < len(inner); {
		if strings.HasPrefix(inner[i:], open) {
			depth++
			i += len(open)
			continue
		}
		if strings.HasPrefix(inner[i:], close) {
			if depth == 0 {
				return false
			}
			depth--
			i += len(close)
			continue
		}
		i++
	}
	return depth == 0
}

// cleanGuillemetQuote strips outer quotation marks (straight double quotes,
// curly double quotes, or Norwegian guillemets) and converts any remaining
// inner guillemets to single quotes so rendering inside «...» never produces
// doubled delimiters like «"..."» or ««...»».
func cleanGuillemetQuote(s string) string {
	s = strings.TrimSpace(s)
	for {
		prev := s
		switch {
		case hasOuterQuotePair(s, `"`, `"`):
			s = strings.TrimSpace(s[1 : len(s)-1])
		case hasOuterQuotePair(s, "«", "»"):
			s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "«"), "»"))
		case hasOuterQuotePair(s, "“", "”"):
			s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "“"), "”"))
		default:
			if strings.HasPrefix(s, `"`) && !strings.Contains(s[1:], `"`) {
				s = strings.TrimSpace(strings.TrimPrefix(s, `"`))
			}
			if strings.HasSuffix(s, `"`) && !strings.Contains(s[:len(s)-1], `"`) {
				s = strings.TrimSpace(strings.TrimSuffix(s, `"`))
			}
		}
		if s == prev {
			break
		}
	}
	if strings.Contains(s, "«") || strings.Contains(s, "»") {
		s = strings.ReplaceAll(s, "«", "‘")
		s = strings.ReplaceAll(s, "»", "’")
	}
	return s
}

func splitSagtStemtRows(rows []sagtStemtRow) (coded, koblet []sagtStemtRow) {
	for _, r := range rows {
		if r.Status == sagtStemtStatusKoblet {
			koblet = append(koblet, r)
		} else {
			coded = append(coded, r)
		}
	}
	return coded, koblet
}

func wordSourceKindLabel(e data.Evidence) string {
	switch e.EvidenceType {
	case "partiprogram":
		return "Partiprogram 2025–2029"
	case "pressemelding":
		return "Pressemelding"
	case "plenumsinnlegg":
		return "Plenumsinnlegg i Stortinget"
	case "uttalelse":
		return "Offentlig uttalelse"
	case "sosiale_medier":
		return "Sosiale medier"
	default:
		return "Offentlig utsagn"
	}
}

func actionTypeLabel(evType string) string {
	switch evType {
	case "voteringsspor":
		return "Voteringsspor"
	case "voteringsresultat":
		return "Voteringsresultat"
	case "budsjettvedtak":
		return "Budsjettvedtak"
	case "vedtak":
		return "Stortingsvedtak"
	case "lovendring":
		return "Lovendring"
	case "innstilling":
		return "Komitéinnstilling"
	case "representantforslag":
		return "Representantforslag"
	case "budsjettforslag":
		return "Budsjettforslag"
	case "komitemerknad":
		return "Komitémerknad"
	default:
		return "Stortingshandling"
	}
}

func actionTypeRank(evType string) int {
	switch evType {
	case "voteringsspor", "voteringsresultat", "budsjettvedtak", "vedtak", "lovendring":
		return 1
	case "innstilling":
		return 2
	case "representantforslag", "budsjettforslag":
		return 3
	case "komitemerknad":
		return 4
	default:
		return 5
	}
}

func statusSortRank(status string) int {
	switch status {
	case sagtStemtStatusUlik:
		return 1
	case sagtStemtStatusSamme:
		return 2
	default:
		return 3
	}
}

func buildSagtStemtView(ds *data.Dataset, snapshotDate string) sagtStemtView {
	partyIndex := make(map[string]int, len(ds.Parties))
	summaries := make([]sagtStemtPartySummary, len(ds.Parties))
	for i, p := range ds.Parties {
		partyIndex[p.ID] = i
		summaries[i] = sagtStemtPartySummary{
			ID:    p.ID,
			Short: p.Short,
			Name:  p.Name,
		}
	}

	// Pre-index programme points by (statementID, partyID) so we scan programs once.
	type progEntry struct {
		prog  data.Program
		point data.ProgramPoint
	}
	progByCell := make(map[string][]progEntry)
	for _, prog := range ds.Programs {
		for _, pt := range prog.Points {
			for _, sid := range pt.Statements {
				key := sid + "\x00" + prog.ID
				progByCell[key] = append(progByCell[key], progEntry{prog: prog, point: pt})
			}
		}
	}

	var rows []sagtStemtRow
	ulikTotal, sammeTotal, kobletTotal := 0, 0, 0

	for _, stmt := range ds.Statements {
		for pIdx, party := range ds.Parties {
			cellItems := ds.EvidenceForCell(stmt.ID, party.ID)

			// Collect Tier-A official parliamentary actions (excluding all word
			// evidence types so a speech/statement is never compared against itself).
			var actionEvs []data.Evidence
			var codedWordEvs []data.Evidence
			var uncodedWordEvs []data.Evidence
			for _, e := range cellItems {
				if isWordEvidence(e) {
					if e.Position != nil {
						codedWordEvs = append(codedWordEvs, e)
					} else {
						uncodedWordEvs = append(uncodedWordEvs, e)
					}
				}
				if e.SourceTier == "A" && e.Position != nil && !isWordEvidence(e) {
					actionEvs = append(actionEvs, e)
				}
			}

			if len(actionEvs) == 0 {
				continue
			}

			// Pick the newest/strongest Tier-A parliamentary action deterministically.
			sort.SliceStable(actionEvs, func(i, j int) bool {
				if actionEvs[i].Date != actionEvs[j].Date {
					return actionEvs[i].Date > actionEvs[j].Date
				}
				ri, rj := actionTypeRank(actionEvs[i].EvidenceType), actionTypeRank(actionEvs[j].EvidenceType)
				if ri != rj {
					return ri < rj
				}
				return actionEvs[i].ID > actionEvs[j].ID
			})
			topAction := actionEvs[0]

			// Guard against self-comparison by ID as well.
			filterOutTop := func(in []data.Evidence) []data.Evidence {
				out := make([]data.Evidence, 0, len(in))
				for _, e := range in {
					if e.ID != topAction.ID {
						out = append(out, e)
					}
				}
				return out
			}
			codedWordEvs = filterOutTop(codedWordEvs)
			uncodedWordEvs = filterOutTop(uncodedWordEvs)

			progEntries := progByCell[stmt.ID+"\x00"+party.ID]
			if len(progEntries) == 0 && len(codedWordEvs) == 0 && len(uncodedWordEvs) == 0 {
				continue
			}

			row := sagtStemtRow{
				StatementID:         stmt.ID,
				StatementNumber:     stmt.Number,
				StatementShort:      stmt.ShortName,
				StatementText:       stmt.Text,
				Dimension:           stmt.Dimension,
				StatementHref:       fmt.Sprintf("/utsagn/%d#party-%s", stmt.Number, party.ID),
				PartyID:             party.ID,
				PartyShort:          party.Short,
				PartyName:           party.Name,
				ActionDate:          dateNO(topAction.Date),
				ActionType:          actionTypeLabel(topAction.EvidenceType),
				ActionSummary:       strings.TrimSpace(topAction.ScanSummary),
				ActionExcerpt:       cleanGuillemetQuote(topAction.VerbatimExcerpt),
				ActionPositionWord:  scoring.PositionWord(topAction.Position),
				ActionPositionLabel: scoring.PositionLabel(topAction.Position),
				ActionSourceName:    strings.TrimSpace(topAction.SourceName),
				ActionSourceURL:     strings.TrimSpace(topAction.SourceURL),
				ActionCount:         len(actionEvs),
			}
			if row.ActionSummary == "" {
				row.ActionSummary = strings.TrimSpace(topAction.ClaimAction)
			}

			// Pick the documented word: prefer a coded word evidence item when one
			// exists (enabling direct coded comparison), otherwise use the verbatim
			// 2025-2029 programme point (preferring one with WordPositions coded for
			// this statement deterministically), otherwise an uncoded Tier-C/word item.
			var wordPos *int
			var wordPosNote string
			switch {
			case len(codedWordEvs) > 0:
				sort.SliceStable(codedWordEvs, func(i, j int) bool {
					if codedWordEvs[i].Date != codedWordEvs[j].Date {
						return codedWordEvs[i].Date > codedWordEvs[j].Date
					}
					return codedWordEvs[i].ID > codedWordEvs[j].ID
				})
				w := codedWordEvs[0]
				wordPos = w.Position
				populateRowWordFromEvidence(&row, w)
			case len(progEntries) > 0:
				pe := progEntries[0]
				for _, cand := range progEntries {
					if _, ok := cand.point.WordPositions[stmt.ID]; ok {
						pe = cand
						break
					}
				}
				row.WordQuote = cleanGuillemetQuote(pe.point.Quote)
				row.WordIsVerbatim = true
				row.WordSourceKind = "Partiprogram 2025–2029"
				row.WordTopic = strings.TrimSpace(pe.point.Topic)
				row.WordWhere = strings.TrimSpace(pe.point.Where)
				row.WordSourceName = strings.TrimSpace(pe.prog.SourceName)
				row.WordSourceURL = strings.TrimSpace(pe.prog.SourceURL)
				if pos, ok := pe.point.WordPositions[stmt.ID]; ok {
					p := pos
					wordPos = &p
					row.HasCodedWord = true
					row.WordPositionWord = scoring.PositionWord(wordPos)
					row.WordPositionLabel = scoring.PositionLabel(wordPos)
					wordPosNote = strings.TrimSpace(pe.point.WordPositionNote)
				} else {
					row.HasCodedWord = false
				}
			default:
				sort.SliceStable(uncodedWordEvs, func(i, j int) bool {
					if uncodedWordEvs[i].Date != uncodedWordEvs[j].Date {
						return uncodedWordEvs[i].Date > uncodedWordEvs[j].Date
					}
					return uncodedWordEvs[i].ID > uncodedWordEvs[j].ID
				})
				populateRowWordFromEvidence(&row, uncodedWordEvs[0])
			}

			// Derive cell summary strictly from scoring.ComputeCell (never from
			// ProgramPoint.WordPositions) so quiz scores stay 100% unchanged.
			cell := scoring.ComputeCell(ds, stmt.ID, party.ID)
			row.CellPositionText = cell.PositionText()
			row.CellEvidensstyrke = cell.Evidensstyrke
			row.CellKonsistens = cell.Konsistens

			ensureSentence := func(s string) string {
				s = strings.TrimSpace(s)
				if s == "" {
					return ""
				}
				if strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
					return s
				}
				return s + "."
			}
			noteSentence := ensureSentence(wordPosNote)

			switch {
			case cell.PositionDisagrees() || cell.ConsistencyKind == scoring.ConsistencyChangedOrSplit:
				row.Status = sagtStemtStatusUlik
				row.StatusLabel = "Ulik retning / skifte"
				if cell.PositionDisagrees() {
					when := "over tid"
					if len(cell.PositionYears) == 1 {
						when = fmt.Sprintf("i %d", cell.PositionYears[0])
					}
					row.ContextNote = fmt.Sprintf(
						"Kildene på dette utsagnet peker i ulik retning %s (%s). %s. Åpne utsagnssiden for hele tidslinjen.",
						when, cell.PositionText(), cell.Konsistens,
					)
				} else {
					row.ContextNote = fmt.Sprintf(
						"%s. Samlet posisjon i kildedatabasen: %s (evidensstyrke: %s).",
						cell.Konsistens, cell.PositionText(), cell.Evidensstyrke,
					)
				}
				if noteSentence != "" {
					row.ContextNote = noteSentence + " " + row.ContextNote
				}
				ulikTotal++
				summaries[pIdx].Ulik++
			case row.HasCodedWord && oppositePositionDirection(wordPos, topAction.Position):
				row.Status = sagtStemtStatusUlik
				row.StatusLabel = "Ulik retning / skifte"
				baseNote := fmt.Sprintf(
					"Det dokumenterte utsagnet (%s) og stortingshandlingen (%s) peker i ulik retning. Samlet vurdering i valgomaten: %s (evidensstyrke: %s).",
					row.WordPositionLabel, row.ActionPositionLabel, cell.PositionText(), cell.Evidensstyrke,
				)
				if noteSentence != "" {
					row.ContextNote = noteSentence + " " + baseNote
				} else {
					row.ContextNote = baseNote
				}
				ulikTotal++
				summaries[pIdx].Ulik++
			case row.HasCodedWord && samePositionDirection(wordPos, topAction.Position):
				row.Status = sagtStemtStatusSamme
				row.StatusLabel = "Samme retning"
				var baseNote string
				if cell.ConsistencyKind == scoring.ConsistencyConsistent || cell.ConsistencyKind == scoring.ConsistencySameDirectionShift {
					baseNote = fmt.Sprintf(
						"Både utsagn og stortingshandling er kodet i samme retning (%s). %s.",
						cell.PositionText(), cell.Konsistens,
					)
				} else {
					baseNote = fmt.Sprintf(
						"Både det dokumenterte utsagnet (%s) og stortingshandlingen (%s) er kodet i samme retning (evidensstyrke: %s).",
						row.WordPositionLabel, row.ActionPositionLabel, cell.Evidensstyrke,
					)
				}
				if noteSentence != "" {
					row.ContextNote = noteSentence + " " + baseNote
				} else {
					row.ContextNote = baseNote
				}
				sammeTotal++
				summaries[pIdx].Samme++
			default:
				row.Status = sagtStemtStatusKoblet
				row.StatusLabel = "Programpunkt koblet til vedtak"
				if row.HasCodedWord {
					baseNote := fmt.Sprintf(
						"Det dokumenterte utsagnet (%s) og stortingshandlingen (%s) gir ikke entydig sammenfallende eller motsatt retning; begge vises side om side (samlet vurdering: %s).",
						row.WordPositionLabel, row.ActionPositionLabel, cell.PositionText(),
					)
					if noteSentence != "" {
						row.ContextNote = noteSentence + " " + baseNote
					} else {
						row.ContextNote = baseNote
					}
				} else if cell.Konsistens != "" &&
					cell.Konsistens != "Ikke nok data til å vurdere utvikling over tid" &&
					cell.Konsistens != "Ingen evidens innhentet ennå" {
					row.ContextNote = fmt.Sprintf(
						"Programpunktet er ikke kodet numerisk alene; det vises ordrett ved siden av stortingshandlingen (%s). %s.",
						cell.PositionText(), cell.Konsistens,
					)
				} else {
					row.ContextNote = fmt.Sprintf(
						"Programpunktet er ikke kodet numerisk alene; det vises ordrett ved siden av stortingshandlingen (%s, evidensstyrke: %s) slik at du kan sammenligne selv.",
						cell.PositionText(), cell.Evidensstyrke,
					)
				}
				kobletTotal++
				summaries[pIdx].Koblet++
			}
			summaries[pIdx].Total++
			rows = append(rows, row)
		}
	}

	// Order by status (documented shifts first, then coded alignments, then
	// programme-to-action pairs), then statement number, then canonical party order.
	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := statusSortRank(rows[i].Status), statusSortRank(rows[j].Status)
		if ri != rj {
			return ri < rj
		}
		if rows[i].StatementNumber != rows[j].StatementNumber {
			return rows[i].StatementNumber < rows[j].StatementNumber
		}
		return partyIndex[rows[i].PartyID] < partyIndex[rows[j].PartyID]
	})

	codedRows, kobletRows := splitSagtStemtRows(rows)

	return sagtStemtView{
		Meta: meta(
			"Sagt mot stemt · ord og stortingsvedtak side om side · Ekte valgomat",
			"Sammenlign hva alle ni stortingspartier selv har sagt i partiprogram og sal med hva de faktisk har stemt og foreslått i Stortinget, med primærkilder.",
			"/sagt-og-stemt",
		),
		SnapshotDate:   snapshotDate,
		PartyCount:     len(ds.Parties),
		StatementCount: len(ds.Statements),
		TotalRows:      len(rows),
		ShownCount:     len(rows),
		UlikTotal:      ulikTotal,
		SammeTotal:     sammeTotal,
		KobletTotal:    kobletTotal,
		PartySummaries: summaries,
		Rows:           rows,
		CodedRows:      codedRows,
		KobletRows:     kobletRows,
	}
}

func populateRowWordFromEvidence(row *sagtStemtRow, w data.Evidence) {
	if ex := cleanGuillemetQuote(w.VerbatimExcerpt); ex != "" {
		row.WordQuote = ex
		row.WordIsVerbatim = true
	} else {
		row.WordQuote = strings.TrimSpace(w.ScanSummary)
		row.WordIsVerbatim = false
	}
	row.WordSourceKind = wordSourceKindLabel(w)
	row.WordWhere = dateNO(w.Date)
	row.WordSourceName = strings.TrimSpace(w.SourceName)
	row.WordSourceURL = strings.TrimSpace(w.SourceURL)
	if w.Position != nil {
		row.HasCodedWord = true
		row.WordPositionWord = scoring.PositionWord(w.Position)
		row.WordPositionLabel = scoring.PositionLabel(w.Position)
	}
}

// filterSagtStemtView narrows base.Rows by optional canonical party ID and
// status without ever mutating the precomputed base view. Unknown or malformed
// values are ignored cleanly.
func filterSagtStemtView(base sagtStemtView, partyID, status string) sagtStemtView {
	p := strings.ToLower(strings.TrimSpace(partyID))
	s := strings.ToLower(strings.TrimSpace(status))

	validParty := false
	for _, ps := range base.PartySummaries {
		if ps.ID == p {
			validParty = true
			break
		}
	}
	if !validParty {
		p = ""
	}

	switch s {
	case sagtStemtStatusUlik, sagtStemtStatusSamme, sagtStemtStatusKoblet:
	default:
		s = ""
	}

	out := base
	out.SelectedParty = p
	out.SelectedStatus = s
	out.Filtered = p != "" || s != ""

	matched := make([]sagtStemtRow, 0, len(base.Rows))
	for _, r := range base.Rows {
		if p != "" && r.PartyID != p {
			continue
		}
		if s != "" && r.Status != s {
			continue
		}
		matched = append(matched, r)
	}
	out.Rows = matched
	out.CodedRows, out.KobletRows = splitSagtStemtRows(matched)
	out.ShownCount = len(matched)
	return out
}
