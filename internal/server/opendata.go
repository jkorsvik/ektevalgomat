package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
)

// Open data (2026-10-23). Until now the dataset was reachable only by
// reading Go or cloning the repo, which is a strange place to keep the one
// thing the project asks a reader to trust. The pages already show every
// claim with its source; these files are the same data in a shape a
// spreadsheet or a script can take, so a reader can check the whole set
// instead of one card at a time.
//
// Generated from data.Store once at server startup, never written out at build
// time: a checked-in export is a second copy of the dataset that can be
// stale while still looking authoritative, which is the exact failure this
// project exists to avoid.
//
// The one thing that must not drift is the column list. evidenceColumns
// below produces the CSV header, the CSV rows, and the table on /data, and a
// test asserts it matches the JSON keys in this order. Adding a field to the
// export without describing it therefore fails, rather than shipping a file
// nobody can read.

// openDataSchemaVersion is bumped when a field is renamed or removed.
// Adding a field does not need a bump: every field is named in the JSON and
// in the CSV header, so a reader that selects by name is unaffected.
const openDataSchemaVersion = 1

// licenceNote is what the site says elsewhere about the licence, in the
// place a data consumer looks for it.
const licenceNote = "AGPL-3.0"

// openDataCacheControl is shared by every /data/* export endpoint. The dataset
// changes only on deploy, so a short shared cache plus ETag revalidation keeps
// scripts and browsers fast without serving stale bytes.
const openDataCacheControl = "public, max-age=600"

// envelope is the shape of both JSON exports. Items, not a bare array, so
// there is somewhere to say which snapshot the file came from; a consumer
// that stores the file can tell when it is out of date without diffing.
type envelope[T any] struct {
	SchemaVersion int    `json:"schema_version"`
	SnapshotDate  string `json:"snapshot_date"`
	Dataset       string `json:"dataset"`
	Licence       string `json:"licence"`
	Count         int    `json:"count"`
	Items         []T    `json:"items"`
}

// statementExport is a statement as published. URL is included because the
// statement's own page is where its evidence lives; a consumer holding only
// this file can point a reader at the page instead of at a bare number.
type statementExport struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	// Dimension is the dimension's Norwegian name, which is also the key
	// the loader uses: "Demokratisk åpenhet". There is no separate slug.
	Dimension       string        `json:"dimension"`
	Text            string        `json:"text"`
	ShortName       string        `json:"short_name"`
	PrimaryQuestion string        `json:"primary_question"`
	CaseTag         string        `json:"case_tag"`
	PracticalStakes *stakesExport `json:"practical_stakes,omitempty"`
	URL             string        `json:"url"`
}

type stakesExport struct {
	Enig  string `json:"enig"`
	Uenig string `json:"uenig"`
}

// evidenceExport is one claim about one party position, with its source.
//
// Position is a pointer on purpose: a party position is -2..2, and "not
// coded" is a third state, not zero. In JSON it marshals as null; in the CSV
// it is an empty cell, and the /data page says so, because a spreadsheet
// that reads "" as 0 would invent a position the site does not claim.
type evidenceExport struct {
	EvidenceID            string   `json:"evidence_id"`
	StatementID           string   `json:"statement_id"`
	SecondaryStatementIDs []string `json:"secondary_statement_ids"`
	PartyID               string   `json:"party_id"`
	Actor                 string   `json:"actor"`
	Date                  string   `json:"date"`
	EvidenceType          string   `json:"evidence_type"`
	EvidenceClass         string   `json:"evidence_class"`
	EvidensstyrkeCap      string   `json:"evidensstyrke_cap"`
	ScanSummary           string   `json:"scan_summary"`
	ClaimAction           string   `json:"claim_action"`
	VerbatimExcerpt       string   `json:"verbatim_excerpt"`
	Status                string   `json:"status"`
	Position              *int     `json:"position"`
	SourceTier            string   `json:"source_tier"`
	SourceName            string   `json:"source_name"`
	SourceURL             string   `json:"source_url"`
	ClaimConfidence       string   `json:"claim_confidence"`
	AttributionConfidence string   `json:"attribution_confidence"`
	ConsistencyFlag       string   `json:"consistency_flag"`
	ContextNote           string   `json:"context_note"`
	RetrievedAt           string   `json:"retrieved_at"`
}

func statementExportOf(s data.Statement) statementExport {
	out := statementExport{
		ID:              s.ID,
		Number:          s.Number,
		Dimension:       s.Dimension,
		Text:            s.Text,
		ShortName:       s.ShortName,
		PrimaryQuestion: s.PrimaryQuestion,
		CaseTag:         s.CaseTag,
		URL:             siteBase + "/utsagn/" + strconv.Itoa(s.Number),
	}
	if s.PracticalStakes != nil {
		out.PracticalStakes = &stakesExport{Enig: s.PracticalStakes.Enig, Uenig: s.PracticalStakes.Uenig}
	}
	return out
}

func evidenceExportOf(e data.Evidence) evidenceExport {
	return evidenceExport{
		EvidenceID:            e.ID,
		StatementID:           e.StatementID,
		SecondaryStatementIDs: e.SecondaryStatementIDs,
		PartyID:               e.PartyID,
		Actor:                 e.Actor,
		Date:                  e.Date,
		EvidenceType:          e.EvidenceType,
		EvidenceClass:         e.EvidenceClass,
		EvidensstyrkeCap:      e.EvidensstyrkeCap,
		ScanSummary:           e.ScanSummary,
		ClaimAction:           e.ClaimAction,
		VerbatimExcerpt:       e.VerbatimExcerpt,
		Status:                e.Status,
		Position:              e.Position,
		SourceTier:            e.SourceTier,
		SourceName:            e.SourceName,
		SourceURL:             e.SourceURL,
		ClaimConfidence:       e.ClaimConfidence,
		AttributionConfidence: e.AttributionConfidence,
		ConsistencyFlag:       e.ConsistencyFlag,
		ContextNote:           e.ContextNote,
		RetrievedAt:           e.RetrievedAt,
	}
}

// evidenceColumn is one column of the CSV, and one row of the table on
// /data. Value renders the cell, so the header and the cells are produced by
// the same list and cannot fall out of step.
type evidenceColumn struct {
	Name  string
	Doc   string
	Value func(evidenceExport) string
}

// evidenceColumns is the whole published shape of an evidence item, in
// order. The names match the JSON keys exactly; TestEvidenceColumnsMatchJSON
// holds that.
var evidenceColumns = []evidenceColumn{
	{"evidence_id", "Unik id for påstanden. Samme som filnavnet i repoet.", func(e evidenceExport) string { return e.EvidenceID }},
	{"statement_id", "Utsagnet påstanden gjelder, som id (utsagn-01).", func(e evidenceExport) string { return e.StatementID }},
	{"secondary_statement_ids", "Andre utsagn kilden også er lagt til grunn for, skilt med ;. Tomt = ingen.", func(e evidenceExport) string { return strings.Join(e.SecondaryStatementIDs, ";") }},
	{"party_id", "Partiet posisjonen gjelder (ap, frp, h, ...). Tomt = institusjonell kilde, ikke et partisyn.", func(e evidenceExport) string { return e.PartyID }},
	{"actor", "Hvem som handlet eller uttalte seg.", func(e evidenceExport) string { return e.Actor }},
	{"date", "Dato for handlingen eller uttalelsen, ikke for nedlastingen (ISO 8601).", func(e evidenceExport) string { return e.Date }},
	{"evidence_type", "Dokumenttypen: votering, innstilling, representantforslag, budsjettvedtak og så videre.", func(e evidenceExport) string { return e.EvidenceType }},
	{"evidence_class", "Hva slags dokument dette er for partiet: eget forslag, egen begrunnelse, stemmegivning.", func(e evidenceExport) string { return e.EvidenceClass }},
	{"evidensstyrke_cap", "Eventuelt tak på hvor sterkt kilden kan telle, med begrunnelse. Tomt = ikke satt.", func(e evidenceExport) string { return e.EvidensstyrkeCap }},
	{"scan_summary", "Én nøktern setning om hva som skjedde. Dette er teksten som vises i kortet.", func(e evidenceExport) string { return e.ScanSummary }},
	{"claim_action", "Påstanden om hva partiet gjorde eller mente, som den står på siden.", func(e evidenceExport) string { return e.ClaimAction }},
	{"verbatim_excerpt", "Ordrett sitat fra kilden. Tomt = det er ikke lagret noe sitat for denne påstanden.", func(e evidenceExport) string { return e.VerbatimExcerpt }},
	{"status", "Hva saken er: fremmet, vedtatt, forkastet, uttalt og så videre.", func(e evidenceExport) string { return e.Status }},
	{"position", "Partiets posisjon -2 til 2. Tomt = ikke kodet, som er en egen tilstand og ikke det samme som 0.", func(e evidenceExport) string {
		if e.Position == nil {
			return ""
		}
		return strconv.Itoa(*e.Position)
	}},
	{"source_tier", "Kildegrad A til E. A = primær og autoritativ, E = OSINT-lead som ennå ikke er verifisert.", func(e evidenceExport) string { return e.SourceTier }},
	{"source_name", "Kilden slik den vises på siden, for eksempel Innst. 135 S (2025–2026).", func(e evidenceExport) string { return e.SourceName }},
	{"source_url", "Lenken til kilden. Prosjektet lagrer ikke en kopi av dokumentet, så en flyttet side gjør påstanden usjekkbar.", func(e evidenceExport) string { return e.SourceURL }},
	{"claim_confidence", "Hvor sikkert påstanden er gjenfunnet i kilden.", func(e evidenceExport) string { return e.ClaimConfidence }},
	{"attribution_confidence", "Hvor sikkert kilden knytter handlingen til dette partiet. Tomt = ikke vurdert.", func(e evidenceExport) string { return e.AttributionConfidence }},
	{"consistency_flag", "Satt når to kilder om samme sak ikke stemmer overens. Tomt = ingen konflikt registrert.", func(e evidenceExport) string { return e.ConsistencyFlag }},
	{"context_note", "Merknad om hva kilden ikke sier, der det er lett å lese for mye inn i den.", func(e evidenceExport) string { return e.ContextNote }},
	{"retrieved_at", "Datoen kilden ble hentet og lest (ISO 8601).", func(e evidenceExport) string { return e.RetrievedAt }},
}

// openDataAsset holds one precomputed /data/* response body and its strong
// SHA-256 ETag. Immutable once constructed, so concurrent handlers read safely.
type openDataAsset struct {
	body               []byte
	etag               string
	contentType        string
	contentDisposition string
}

type openDataBundle struct {
	utsagnJSON     openDataAsset
	cellerJSON     openDataAsset
	evidensJSON    openDataAsset
	evidensCSV     openDataAsset
	kildetekstJSON openDataAsset
	moterJSON      openDataAsset
}

func newOpenDataAsset(body []byte, contentType, contentDisposition string) openDataAsset {
	sum := sha256.Sum256(body)
	return openDataAsset{
		body:               body,
		etag:               fmt.Sprintf(`"%x"`, sum),
		contentType:        contentType,
		contentDisposition: contentDisposition,
	}
}

// etagMatches checks RFC 9110 If-None-Match weak comparison, supporting "*" ,
// weak "W/" tags, and comma-separated ETag lists.
func etagMatches(ifNoneMatch, etag string) bool {
	if strings.TrimSpace(ifNoneMatch) == "" {
		return false
	}
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(ifNoneMatch, ",") {
		tok := strings.TrimSpace(part)
		if tok == "*" {
			return true
		}
		if strings.TrimPrefix(tok, "W/") == target {
			return true
		}
	}
	return false
}

func (a openDataAsset) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("ETag", a.etag)
	w.Header().Set("Cache-Control", openDataCacheControl)
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), a.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", a.contentType)
	if a.contentDisposition != "" {
		w.Header().Set("Content-Disposition", a.contentDisposition)
	}
	_, _ = w.Write(a.body)
}

func marshalIndentedJSON(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func buildStatementsAsset(ds *data.Dataset) (openDataAsset, error) {
	items := make([]statementExport, 0, len(ds.Statements))
	for _, s := range ds.Statements {
		items = append(items, statementExportOf(s))
	}
	body, err := marshalIndentedJSON(envelope[statementExport]{
		SchemaVersion: openDataSchemaVersion,
		SnapshotDate:  SnapshotDate,
		Dataset:       "utsagn",
		Licence:       licenceNote,
		Count:         len(items),
		Items:         items,
	})
	if err != nil {
		return openDataAsset{}, err
	}
	return newOpenDataAsset(body, "application/json; charset=utf-8", ""), nil
}

func buildEvidenceJSONAsset(ds *data.Dataset) (openDataAsset, error) {
	items := make([]evidenceExport, 0, len(ds.Evidence))
	for _, e := range ds.Evidence {
		items = append(items, evidenceExportOf(e))
	}
	body, err := marshalIndentedJSON(envelope[evidenceExport]{
		SchemaVersion: openDataSchemaVersion,
		SnapshotDate:  SnapshotDate,
		Dataset:       "evidens",
		Licence:       licenceNote,
		Count:         len(items),
		Items:         items,
	})
	if err != nil {
		return openDataAsset{}, err
	}
	return newOpenDataAsset(body, "application/json; charset=utf-8", ""), nil
}

// writeEvidenceCSV writes the same rows as evidens.json, flat, flushing and
// returning any underlying csv.Writer error explicitly.
//
// No byte-order mark. A BOM makes Excel show æøå correctly on a double
// click, but it also turns the first header into "\ufeffevidence_id", which
// breaks a reader's join in Python or R with no error worth the name. A
// machine-correct file plus one line of instructions on /data is the better
// trade: the instructions can be read, a silent parse failure cannot.
func writeEvidenceCSV(w io.Writer, ds *data.Dataset) error {
	cw := csv.NewWriter(w)
	header := make([]string, len(evidenceColumns))
	for i, c := range evidenceColumns {
		header[i] = c.Name
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, e := range ds.Evidence {
		row := evidenceExportOf(e)
		cells := make([]string, len(evidenceColumns))
		for i, c := range evidenceColumns {
			cells[i] = c.Value(row)
		}
		if err := cw.Write(cells); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func buildEvidenceCSVAsset(ds *data.Dataset) (openDataAsset, error) {
	var buf bytes.Buffer
	if err := writeEvidenceCSV(&buf, ds); err != nil {
		return openDataAsset{}, err
	}
	return newOpenDataAsset(
		buf.Bytes(),
		"text/csv; charset=utf-8",
		`attachment; filename="ektevalgomat-evidens.csv"`,
	), nil
}

// windowLicenceNote is deliberately not licenceNote. The statements, parties
// and claims are this project's own and carry AGPL-3.0. The source excerpts
// do not: they are quotations from Stortinget, the parties and the press,
// stored so a dead link cannot erase what a claim rests on. Reusing
// "AGPL-3.0" here would tell a reader they may relicense someone else's words.
const windowLicenceNote = "utdragene tilhører kildene sine; se source_url"

// sourceWindowExport is one archived window as a file, with the provenance
// that lets a reader check the quotation without trusting this site.
type sourceWindowExport struct {
	EvidenceID     string `json:"evidence_id"`
	SourceURL      string `json:"source_url"`
	FetchedURL     string `json:"fetched_url"`
	FetchedAt      string `json:"fetched_at"`
	DocumentSHA256 string `json:"document_sha256"`
	DocumentBytes  int    `json:"document_bytes"`
	WindowChars    int    `json:"window_chars"`
	ExcerptChars   int    `json:"excerpt_chars"`
	Fragments      int    `json:"fragments"`
	Text           string `json:"text"`
}

func buildWindowsJSONAsset() (openDataAsset, error) {
	windows := data.SourceWindows()
	items := make([]sourceWindowExport, 0, len(windows))
	for _, sw := range windows {
		items = append(items, sourceWindowExport{
			EvidenceID:     sw.EvidenceID,
			SourceURL:      sw.SourceURL,
			FetchedURL:     sw.FetchedURL,
			FetchedAt:      sw.FetchedAt,
			DocumentSHA256: sw.DocumentSHA256,
			DocumentBytes:  sw.DocumentBytes,
			WindowChars:    sw.WindowChars,
			ExcerptChars:   sw.ExcerptChars,
			Fragments:      sw.Fragments,
			Text:           sw.Text,
		})
	}
	body, err := marshalIndentedJSON(envelope[sourceWindowExport]{
		SchemaVersion: openDataSchemaVersion,
		SnapshotDate:  SnapshotDate,
		Dataset:       "kildetekst",
		Licence:       windowLicenceNote,
		Count:         len(items),
		Items:         items,
	})
	if err != nil {
		return openDataAsset{}, err
	}
	return newOpenDataAsset(body, "application/json; charset=utf-8", ""), nil
}

// lobbyLicenceNote keeps the parties' meeting text distinct from this project's
// own AGPL content. Source metadata and original CSV links travel in sources.
const lobbyLicenceNote = "møteteksten tilhører partiene; se sources"

func buildLobbyJSONAsset() (openDataAsset, error) {
	index := data.Lobby()
	body, err := marshalIndentedJSON(struct {
		SchemaVersion int                 `json:"schema_version"`
		SnapshotDate  string              `json:"snapshot_date"`
		Dataset       string              `json:"dataset"`
		Licence       string              `json:"licence"`
		Count         int                 `json:"count"`
		Sources       []data.LobbySource  `json:"sources"`
		Items         []data.LobbyMeeting `json:"items"`
	}{
		SchemaVersion: openDataSchemaVersion,
		SnapshotDate:  index.GeneratedAt,
		Dataset:       "moter",
		Licence:       lobbyLicenceNote,
		Count:         len(index.Meetings),
		Sources:       index.Sources,
		Items:         index.Meetings,
	})
	if err != nil {
		return openDataAsset{}, err
	}
	return newOpenDataAsset(body, "application/json; charset=utf-8", ""), nil
}

// cellExport is one derived (statement, party) cell as the quiz and statement
// pages see it: the newest coded position, the min/max range across all coded
// rows, the evidence strength, the multi-year consistency summary, and the IDs
// of the underlying evidence items.
type cellExport struct {
	StatementID        string   `json:"statement_id"`
	StatementNumber    int      `json:"statement_number"`
	Dimension          string   `json:"dimension"`
	PartyID            string   `json:"party_id"`
	PartyShort         string   `json:"party_short"`
	PartyPosition      *int     `json:"party_position"`
	PositionMin        int      `json:"position_min"`
	PositionMax        int      `json:"position_max"`
	PositionYears      []int    `json:"position_years"`
	Evidensstyrke      string   `json:"evidensstyrke"`
	EvidensstyrkeCount int      `json:"evidensstyrke_count"`
	EvidensstyrkeBasis int      `json:"evidensstyrke_basis"`
	Konsistens         string   `json:"konsistens"`
	EvidenceIDs        []string `json:"evidence_ids"`
}

func buildCellsJSONAsset(ds *data.Dataset) (openDataAsset, error) {
	items := make([]cellExport, 0, len(ds.Statements)*len(ds.Parties))
	for _, s := range ds.Statements {
		for _, p := range ds.Parties {
			c := scoring.ComputeCell(ds, s.ID, p.ID)
			evs := ds.EvidenceForCell(s.ID, p.ID)
			ids := make([]string, 0, len(evs))
			for _, e := range evs {
				ids = append(ids, e.ID)
			}
			years := c.PositionYears
			if years == nil {
				years = []int{}
			}
			items = append(items, cellExport{
				StatementID:        s.ID,
				StatementNumber:    s.Number,
				Dimension:          s.Dimension,
				PartyID:            p.ID,
				PartyShort:         p.Short,
				PartyPosition:      c.PartyPosition,
				PositionMin:        c.PositionMin,
				PositionMax:        c.PositionMax,
				PositionYears:      years,
				Evidensstyrke:      c.Evidensstyrke,
				EvidensstyrkeCount: c.EvidensstyrkeCount,
				EvidensstyrkeBasis: c.EvidensstyrkeBasis,
				Konsistens:         c.Konsistens,
				EvidenceIDs:        ids,
			})
		}
	}
	body, err := marshalIndentedJSON(envelope[cellExport]{
		SchemaVersion: openDataSchemaVersion,
		SnapshotDate:  SnapshotDate,
		Dataset:       "celler",
		Licence:       licenceNote,
		Count:         len(items),
		Items:         items,
	})
	if err != nil {
		return openDataAsset{}, err
	}
	return newOpenDataAsset(body, "application/json; charset=utf-8", ""), nil
}

func buildOpenDataBundle(ds *data.Dataset) openDataBundle {
	utsagn, err := buildStatementsAsset(ds)
	if err != nil {
		panic("server: building /data/utsagn.json: " + err.Error())
	}
	celler, err := buildCellsJSONAsset(ds)
	if err != nil {
		panic("server: building /data/celler.json: " + err.Error())
	}
	evidensJSON, err := buildEvidenceJSONAsset(ds)
	if err != nil {
		panic("server: building /data/evidens.json: " + err.Error())
	}
	evidensCSV, err := buildEvidenceCSVAsset(ds)
	if err != nil {
		panic("server: building /data/evidens.csv: " + err.Error())
	}
	kildetekst, err := buildWindowsJSONAsset()
	if err != nil {
		panic("server: building /data/kildetekst.json: " + err.Error())
	}
	moter, err := buildLobbyJSONAsset()
	if err != nil {
		panic("server: building /data/moter.json: " + err.Error())
	}
	return openDataBundle{
		utsagnJSON:     utsagn,
		cellerJSON:     celler,
		evidensJSON:    evidensJSON,
		evidensCSV:     evidensCSV,
		kildetekstJSON: kildetekst,
		moterJSON:      moter,
	}
}
