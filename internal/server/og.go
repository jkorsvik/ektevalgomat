package server

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/jkorsvik/ektevalgomat/internal/data"
)

const (
	ogWidth        = 1200
	ogHeight       = 630
	ogCacheControl = "public, max-age=86400"
)

var (
	ogPaperBG     = color.RGBA{0xf7, 0xf5, 0xf0, 0xff}
	ogSurfaceBG   = color.RGBA{0xfa, 0xf9, 0xf6, 0xff}
	ogInkColor    = color.RGBA{0x1c, 0x1d, 0x21, 0xff}
	ogMutedColor  = color.RGBA{0x5b, 0x5e, 0x66, 0xff}
	ogLineColor   = color.RGBA{0xe2, 0xde, 0xd5, 0xff}
	ogBrandAccent = color.RGBA{0x5b, 0x3e, 0x8c, 0xff}
)

// ogPartyPalette matches web/static/css/rommet.css (--parti-*) so shared party
// preview cards carry the exact same data colour as the site.
var ogPartyPalette = map[string]struct {
	strip color.RGBA
	text  color.RGBA
}{
	"ap":   {strip: color.RGBA{0xd7, 0x26, 0x3d, 0xff}, text: color.RGBA{0xb2, 0x1b, 0x30, 0xff}},
	"frp":  {strip: color.RGBA{0x1f, 0x4b, 0x99, 0xff}, text: color.RGBA{0x1f, 0x4b, 0x99, 0xff}},
	"h":    {strip: color.RGBA{0x2f, 0x6f, 0xd0, 0xff}, text: color.RGBA{0x1f, 0x54, 0xa8, 0xff}},
	"krf":  {strip: color.RGBA{0xe3, 0xb5, 0x05, 0xff}, text: color.RGBA{0x7a, 0x60, 0x00, 0xff}},
	"mdg":  {strip: color.RGBA{0x2f, 0x7d, 0x32, 0xff}, text: color.RGBA{0x24, 0x64, 0x27, 0xff}},
	"rodt": {strip: color.RGBA{0x8e, 0x1b, 0x23, 0xff}, text: color.RGBA{0x8e, 0x1b, 0x23, 0xff}},
	"sp":   {strip: color.RGBA{0x6b, 0x8e, 0x23, 0xff}, text: color.RGBA{0x4d, 0x69, 0x15, 0xff}},
	"sv":   {strip: color.RGBA{0xc1, 0x46, 0x2f, 0xff}, text: color.RGBA{0x9e, 0x35, 0x21, 0xff}},
	"v":    {strip: color.RGBA{0x0f, 0x8f, 0x8a, 0xff}, text: color.RGBA{0x0b, 0x6e, 0x6a, 0xff}},
}

type ogCardSpec struct {
	Kicker      string
	Headline    string
	Subtitle    string
	AccentStrip color.RGBA
	AccentText  color.RGBA
	Alt         string
}

var ogSiteCard = ogCardSpec{
	Kicker:      "EKTE VALGOMAT",
	Headline:    "Hvert partistandpunkt har en primærkilde",
	Subtitle:    "Hva partiene lovet, foreslo og stemte i Stortinget — med lenke til dokumentet det står i.",
	AccentStrip: ogBrandAccent,
	AccentText:  ogBrandAccent,
	Alt:         "Ekte valgomat — hvert partistandpunkt har en primærkilde",
}

var ogNaCard = ogCardSpec{
	Kicker:      "STORTINGET NÅ · 2026–2027",
	Headline:    "Hva skjer nå på Stortinget",
	Subtitle:    "Siste delte voteringer, partiavvik, forslag, skriftlige spørsmål, Riksrevisjonen og vervregisteret.",
	AccentStrip: ogBrandAccent,
	AccentText:  ogBrandAccent,
	Alt:         "Hva skjer nå på Stortinget — voteringer, partiavvik, forslag, revisjon og verv på Ekte valgomat",
}

// ogSideCards defines the allowlisted editorial preview cards served at
// /og/side/{slug}.png and referenced by pageMeta. Unknown slugs return 404.
var ogSideCards = map[string]ogCardSpec{
	"sammenlign": {
		Kicker:      "SAMMENLIGN PARTIER",
		Headline:    "To valgfrie stortingspartier — side om side",
		Subtitle:    "Voteringer, kodede utsagn, partipenger fra SSB, 2027-budsjett og åpenhet med kilder.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Sammenlign partier — to stortingspartier side om side på Ekte valgomat",
	},
	"sagt-og-stemt": {
		Kicker:      "SAGT MOT STEMT",
		Headline:    "Hva partiene sa — og hva de stemte i Stortinget",
		Subtitle:    "Alle ni stortingspartier målt etter samme målestokk, med primærkilder.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Sagt mot stemt — hva partiene sa mot hva de stemte i Stortinget på Ekte valgomat",
	},
	"folg-pengene": {
		Kicker:      "FØLG PENGENE",
		Headline:    "Partipenger, åpne verv, voteringer og budsjett",
		Subtitle:    "Fire steg gjennom pengestrømmer og makt på tvers av ni stortingspartier.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Følg pengene — partipenger, verv, voteringer og budsjett på Ekte valgomat",
	},
	"budsjett": {
		Kicker:      "STATSBUDSJETTET",
		Headline:    "Regjeringens forslag mot partienes alternative budsjett",
		Subtitle:    "Rammeområder, budsjettposter og dokumenterte prioriteringer i Stortinget.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Statsbudsjettet — regjeringens forslag mot partienes alternative budsjett på Ekte valgomat",
	},
	"penger": {
		Kicker:      "PARTIFINANSIERING",
		Headline:    "Hvem betaler for de norske stortingspartiene?",
		Subtitle:    "Offentlig partistøtte, bidragsytere og regnskap fra Partifinansiering.no.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Penger — hvem som finansierer de norske stortingspartiene på Ekte valgomat",
	},
	"personer": {
		Kicker:      "PERSONER OG VERV",
		Headline:    "Offentlige verv og roller på tvers av partiene",
		Subtitle:    "Stortingsrepresentanter, regjeringsroller og styreverv med primærkilde.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Personer — offentlige verv og roller på tvers av partiene på Ekte valgomat",
	},
	"partier": {
		Kicker:      "PARTIPROGRAMMENE 2025–2029",
		Headline:    "Hva partiene selv lover — sitert med side",
		Subtitle:    "Sammenlign alle ni stortingspartiers valgprogram tema for tema.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Partiprogrammene 2025–2029 — hva partiene lover sitert med side på Ekte valgomat",
	},
	"metode": {
		Kicker:      "METODE OG KILDEHIERARKI",
		Headline:    "Slik blir hver partiposisjon dokumentert",
		Subtitle:    "Skillet mellom kilder og redaksjonell koding — tre separate mål, aldri én skjult score.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Metode — slik blir partiposisjoner dokumentert og kodet på Ekte valgomat",
	},
	"data": {
		Kicker:      "ÅPNE DATA",
		Headline:    "Hele datasettet som åpne JSON- og CSV-filer",
		Subtitle:    "Utsagn, partiposisjoner, primærkilder og kildetekstvinduer under AGPL-3.0.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Åpne data — hele datasettet som JSON og CSV på Ekte valgomat",
	},
	"resultat": {
		Kicker:      "DITT RESULTAT",
		Headline:    "Hvilke partier ligger nærmest dine svar?",
		Subtitle:    "Regnes ut lokalt i nettleseren din — ingen svar sendes til noen server.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Resultat — sammenlign dine svar med dokumenterte partiposisjoner på Ekte valgomat",
	},
	"utforsk": {
		Kicker:      "UTFORSK KILDENE",
		Headline:    "Start med et spørsmål — sjekk kildene selv",
		Subtitle:    "Søk i utsagn, voteringer, partipenger, statsbudsjett og statlig eierskap.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Utforsk — søk i utsagn, voteringer, partipenger og budsjett på Ekte valgomat",
	},
	"kart": {
		Kicker:      "KARTET",
		Headline:    "Hva hvert parti har gjort, sakområde for sakområde",
		Subtitle:    "Dokumenterte posisjoner og tidsspenn bak kildene for alle ni partier.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Kartet — hva hvert parti har gjort per sakområde på Ekte valgomat",
	},
	"stemmer": {
		Kicker:      "STEMMEMØNSTER",
		Headline:    "Hvem stemmer faktisk sammen i Stortinget?",
		Subtitle:    "Parvis enighet mellom alle ni partier beregnet fra stortingsvoteringer.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Stemmemønster — hvem som stemmer sammen i Stortinget på Ekte valgomat",
	},
	"tidslinje": {
		Kicker:      "ÅR FOR ÅR",
		Headline:    "Hva partiene gjorde, og når de skiftet kurs",
		Subtitle:    "Sakområde for sakområde uten å glatte bort endringer over tid.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "År for år — hva partiene gjorde og når de skiftet kurs på Ekte valgomat",
	},
	"rommet": {
		Kicker:      "UENIGHETER",
		Headline:    "Konkrete saker der partiene står mot hverandre",
		Subtitle:    "Sammenlign to partier direkte på vedtak, forslag og voteringer.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Uenigheter — sammenlign to partier sak for sak på Ekte valgomat",
	},
	"makt": {
		Kicker:      "MAKT I STORTINGET",
		Headline:    "Mandater, representantforslag og revisjon",
		Subtitle:    "Hvem som fremmer forslag, hvem som får flertall og hva som blir revidert.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Makt — mandater, forslag og revisjon i Stortinget på Ekte valgomat",
	},
	"eierskap": {
		Kicker:      "STATENS EIERSKAP",
		Headline:    "Hva staten eier, og hvor stor eierandelen er",
		Subtitle:    "Oversikt over statens direkte eierskap i norske selskaper fra eierskapsberetningen.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Statens eierskap — hva staten eier og hvor mye på Ekte valgomat",
	},
	"bidra": {
		Kicker:      "BIDRA OG KILDESJEKK",
		Headline:    "Hjelp oss å dokumentere det som mangler",
		Subtitle:    "Rapporter feil i kilder eller tips om offentlige utsagn som bør sjekkes mot Stortinget.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Bidra — rapporter kilder eller foreslå utsagn på Ekte valgomat",
	},
	"om": {
		Kicker:      "OM EKTE VALGOMAT",
		Headline:    "Hvorfor prosjektet finnes, og hva som er bygget",
		Subtitle:    "Åpen kildekode, uavhengig dokumentasjon og åpen korreksjonslogg.",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
		Alt:         "Om Ekte valgomat — hvorfor prosjektet finnes og hva som er bygget",
	},
	"na": ogNaCard,
}

const maxOGCacheEntries = 512

type ogPNGAsset struct {
	body []byte
	etag string
}

type ogCacheEntry struct {
	key   string
	asset ogPNGAsset
}

// ogStore renders and caches Open Graph PNG cards safely across concurrent
// HTTP handlers using a bounded LRU cache so memory remains capped while
// hot cards serve without re-encoding.
type ogStore struct {
	ds         *data.Dataset
	statements map[int]data.Statement
	mu         sync.Mutex
	maxEntries int
	cache      map[string]*list.Element
	lru        *list.List
}

func newOGStore(ds *data.Dataset) *ogStore {
	return newOGStoreWithCap(ds, maxOGCacheEntries)
}

func newOGStoreWithCap(ds *data.Dataset, maxEntries int) *ogStore {
	if maxEntries <= 0 {
		maxEntries = maxOGCacheEntries
	}
	stmts := make(map[int]data.Statement, len(ds.Statements))
	for _, s := range ds.Statements {
		stmts[s.Number] = s
	}
	return &ogStore{
		ds:         ds,
		statements: stmts,
		maxEntries: maxEntries,
		cache:      make(map[string]*list.Element),
		lru:        list.New(),
	}
}

func (s *ogStore) getOrRender(key string, spec ogCardSpec) ogPNGAsset {
	s.mu.Lock()
	if elem, ok := s.cache[key]; ok {
		s.lru.MoveToFront(elem)
		asset := elem.Value.(ogCacheEntry).asset
		s.mu.Unlock()
		return asset
	}
	s.mu.Unlock()

	pngBytes := renderOGCardPNG(spec)
	sum := sha256.Sum256(pngBytes)
	asset := ogPNGAsset{
		body: pngBytes,
		etag: fmt.Sprintf(`"%x"`, sum),
	}

	s.mu.Lock()
	if elem, ok := s.cache[key]; ok {
		s.lru.MoveToFront(elem)
		existing := elem.Value.(ogCacheEntry).asset
		s.mu.Unlock()
		return existing
	}
	elem := s.lru.PushFront(ogCacheEntry{key: key, asset: asset})
	s.cache[key] = elem
	for s.lru.Len() > s.maxEntries {
		oldest := s.lru.Back()
		if oldest == nil {
			break
		}
		s.lru.Remove(oldest)
		delete(s.cache, oldest.Value.(ogCacheEntry).key)
	}
	s.mu.Unlock()
	return asset
}

func (a ogPNGAsset) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("ETag", a.etag)
	w.Header().Set("Cache-Control", ogCacheControl)
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), a.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(a.body)
}

func (s *ogStore) handleSite(w http.ResponseWriter, r *http.Request) {
	s.getOrRender("site", ogSiteCard).serve(w, r)
}

func (s *ogStore) handleNa(w http.ResponseWriter, r *http.Request) {
	s.getOrRender("na", ogNaCard).serve(w, r)
}

func (s *ogStore) handleSide(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("file")
	if !strings.HasSuffix(raw, ".png") {
		http.NotFound(w, r)
		return
	}
	slug := strings.TrimSuffix(raw, ".png")
	spec, ok := ogSideCards[slug]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.getOrRender("side:"+slug, spec).serve(w, r)
}

func (s *ogStore) handleStatement(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("file")
	if !strings.HasSuffix(raw, ".png") {
		http.NotFound(w, r)
		return
	}
	numStr := strings.TrimSuffix(raw, ".png")
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 || strconv.Itoa(n) != numStr {
		http.NotFound(w, r)
		return
	}
	st, ok := s.statements[n]
	if !ok {
		http.NotFound(w, r)
		return
	}
	kicker := fmt.Sprintf("Utsagn %d", st.Number)
	if strings.TrimSpace(st.Dimension) != "" {
		kicker += " · " + st.Dimension
	}
	spec := ogCardSpec{
		Kicker:      kicker,
		Headline:    strings.TrimSpace(st.Text),
		Subtitle:    "Dokumenterte partiposisjoner fra Stortinget",
		AccentStrip: ogBrandAccent,
		AccentText:  ogBrandAccent,
	}
	s.getOrRender("utsagn:"+numStr, spec).serve(w, r)
}

func (s *ogStore) handleParty(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("file")
	if !strings.HasSuffix(raw, ".png") {
		http.NotFound(w, r)
		return
	}
	id := strings.TrimSuffix(raw, ".png")
	if id == "" || id != strings.ToLower(id) {
		http.NotFound(w, r)
		return
	}
	party, ok := s.ds.Party(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	accentStrip := ogBrandAccent
	accentText := ogBrandAccent
	if pal, ok := ogPartyPalette[party.ID]; ok {
		accentStrip = pal.strip
		accentText = pal.text
	}
	spec := ogCardSpec{
		Kicker:      "Stortingsparti · " + party.Short,
		Headline:    party.Name,
		Subtitle:    "Stortingsvalgprogram, stemmer, budsjett og partipenger",
		AccentStrip: accentStrip,
		AccentText:  accentText,
	}
	s.getOrRender("parti:"+party.ID, spec).serve(w, r)
}

func (s *ogStore) handlePerson(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("file")
	if !strings.HasSuffix(raw, ".png") {
		http.NotFound(w, r)
		return
	}
	id := strings.TrimSuffix(raw, ".png")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	p, ok := data.PersonByID(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	party, _ := s.ds.Party(p.PartyID)
	rep, hasRep := representativeByID(p.ID)
	county := ""
	displayName := formatPersonDisplayName(p.Name)
	if hasRep {
		county = rep.County
		if rep.FirstName != "" && rep.LastName != "" {
			displayName = rep.FirstName + " " + rep.LastName
		}
	}

	accentStrip := ogBrandAccent
	accentText := ogBrandAccent
	if pal, ok := ogPartyPalette[p.PartyID]; ok {
		accentStrip = pal.strip
		accentText = pal.text
	}

	kicker := "Stortingsrepresentant"
	if party.Name != "" {
		kicker = party.Name
		if party.Short != "" {
			kicker += " (" + party.Short + ")"
		}
	}
	if county != "" {
		kicker += " · " + county
	}

	spec := ogCardSpec{
		Kicker:      kicker,
		Headline:    displayName,
		Subtitle:    personOGSubtitle(p),
		AccentStrip: accentStrip,
		AccentText:  accentText,
	}
	s.getOrRender("person:"+p.ID, spec).serve(w, r)
}

func personOGSubtitle(p data.Person) string {
	var parts []string
	seats := data.CommitteesForPerson(p.ID)
	if len(seats) > 0 {
		parts = append(parts, seats[0].CommitteeName)
	}
	if v, ok := data.PersonVotesFor(p.ID); ok && v.Voted > 0 {
		parts = append(parts, fmt.Sprintf("%s av %s stemmer", thousands(v.Voted), thousands(v.Divisions)))
	}
	props := len(data.ProposalsForPerson(p.ID))
	qs := len(data.QuestionsForPerson(p.ID))
	if props > 0 || qs > 0 {
		parts = append(parts, fmt.Sprintf("%d forslag · %d spørsmål", props, qs))
	}
	if len(parts) == 0 {
		return "Offentlige roller, verv og stortingsaktivitet med primærkilder"
	}
	return strings.Join(parts, " · ")
}

// ---- Editorial PNG rendering (pure Go stdlib) ------------------------------

type ogPaletteLayout struct {
	palette         color.Palette
	paperIdx        uint8
	surfaceIdx      uint8
	lineIdx         uint8
	stripIdx        uint8
	inkOnPaper      uint8
	mutedOnPaper    uint8
	accentOnPaper   uint8
	mutedOnSurface  uint8
	accentOnSurface uint8
}

const ogRampSteps = 32

func buildOGPalette(strip, accentText color.RGBA) ogPaletteLayout {
	p := make(color.Palette, 0, 4+5*ogRampSteps)
	p = append(p, ogPaperBG, ogSurfaceBG, ogLineColor, strip)

	addRamp := func(bg, fg color.RGBA) uint8 {
		base := uint8(len(p))
		for i := 0; i < ogRampSteps; i++ {
			a := uint32(i*255) / (ogRampSteps - 1)
			inv := 255 - a
			p = append(p, color.RGBA{
				R: uint8((uint32(fg.R)*a + uint32(bg.R)*inv + 127) / 255),
				G: uint8((uint32(fg.G)*a + uint32(bg.G)*inv + 127) / 255),
				B: uint8((uint32(fg.B)*a + uint32(bg.B)*inv + 127) / 255),
				A: 0xff,
			})
		}
		return base
	}

	return ogPaletteLayout{
		palette:         p,
		paperIdx:        0,
		surfaceIdx:      1,
		lineIdx:         2,
		stripIdx:        3,
		inkOnPaper:      addRamp(ogPaperBG, ogInkColor),
		mutedOnPaper:    addRamp(ogPaperBG, ogMutedColor),
		accentOnPaper:   addRamp(ogPaperBG, accentText),
		mutedOnSurface:  addRamp(ogSurfaceBG, ogMutedColor),
		accentOnSurface: addRamp(ogSurfaceBG, accentText),
	}
}

func fillPalettedRect(img *image.Paletted, r image.Rectangle, idx uint8) {
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := img.Pix[y*img.Stride+r.Min.X : y*img.Stride+r.Max.X]
		for i := range row {
			row[i] = idx
		}
	}
}

func renderOGCardPNG(spec ogCardSpec) []byte {
	pal := buildOGPalette(spec.AccentStrip, spec.AccentText)
	img := image.NewPaletted(image.Rect(0, 0, ogWidth, ogHeight), pal.palette)
	// Paper background is index 0 (already zero-initialized in img.Pix).

	// Top editorial accent bar (brand violet or party colour).
	fillPalettedRect(img, image.Rect(0, 0, ogWidth, 16), pal.stripIdx)

	// Subtle paper card inset band on the footer for visual grounding.
	fillPalettedRect(img, image.Rect(0, 536, ogWidth, ogHeight), pal.surfaceIdx)

	const (
		marginX = 84.0
		maxW    = ogWidth - 2*marginX
	)

	// Brand mark [e] and wordmark in the masthead.
	drawBrandMark(img, marginX, 58, 44, pal.accentOnPaper)
	drawText(img, "EKTE VALGOMAT", marginX+60, 70, 21, 2.5, 0.08, pal.inkOnPaper)

	// Masthead hairline divider.
	fillPalettedRect(img, image.Rect(int(marginX), 124, ogWidth-int(marginX), 126), pal.lineIdx)

	// Kicker (uppercase editorial label).
	kicker := strings.ToUpper(strings.TrimSpace(spec.Kicker))
	kickerLines := wrapText(kicker, 22, 0.05, maxW, 1)
	if len(kickerLines) > 0 {
		drawText(img, kickerLines[0], marginX, 158, 22, 2.5, 0.05, pal.accentOnPaper)
	}

	// Main headline with adaptive sizing and generous 1.42 line height so
	// descenders (g, p, y) never touch ascenders (b, d, h, l, å) on the next line.
	headline := strings.TrimSpace(spec.Headline)
	hlSize, hlStroke, hlLines := fitHeadline(headline, maxW)
	hlLineHeight := hlSize * 1.42
	hlY := 214.0
	if len(hlLines) == 1 {
		hlY = 236.0
	} else if len(hlLines) == 2 {
		hlY = 218.0
	}
	for i, line := range hlLines {
		drawText(img, line, marginX, hlY+float64(i)*hlLineHeight, hlSize, hlStroke, 0.01, pal.inkOnPaper)
	}

	// Receipt subtitle below the headline.
	subSize := 24.0
	subStroke := 2.1
	subLines := wrapText(strings.TrimSpace(spec.Subtitle), subSize, 0.01, maxW, 2)
	subY := hlY + float64(len(hlLines))*hlLineHeight + 22.0
	minSubY := 430.0
	if subY < minSubY && len(hlLines) <= 2 {
		subY = minSubY
	}
	maxSubY := 492.0 - float64(len(subLines)-1)*(subSize*1.42)
	if subY > maxSubY {
		subY = maxSubY
	}
	for i, line := range subLines {
		drawText(img, line, marginX, subY+float64(i)*(subSize*1.42), subSize, subStroke, 0.01, pal.mutedOnPaper)
	}

	// Footer hairline + domain & trust line.
	fillPalettedRect(img, image.Rect(int(marginX), 535, ogWidth-int(marginX), 537), pal.lineIdx)
	drawText(img, "ektevalgomat.no", marginX, 568, 23, 2.5, 0.02, pal.accentOnSurface)

	rightTag := "Primærkilder · Ingen sporing"
	rightW := measureText(rightTag, 20, 0.02)
	drawText(img, rightTag, float64(ogWidth)-marginX-rightW, 571, 20, 2.0, 0.02, pal.mutedOnSurface)

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		panic("server: encoding og png: " + err.Error())
	}
	return buf.Bytes()
}

func fitHeadline(text string, maxW float64) (size, stroke float64, lines []string) {
	candidates := []struct {
		size     float64
		stroke   float64
		maxLines int
	}{
		{60, 5.2, 2},
		{50, 4.5, 3},
		{42, 3.9, 3},
		{36, 3.4, 4},
		{32, 3.1, 4},
	}
	for _, c := range candidates {
		wrapped, truncated := wrapTextCheck(text, c.size, 0.01, maxW, c.maxLines)
		if !truncated {
			return c.size, c.stroke, wrapped
		}
	}
	last := candidates[len(candidates)-1]
	return last.size, last.stroke, wrapText(text, last.size, 0.01, maxW, last.maxLines)
}

var (
	ogBrandMarkOnce sync.Once
	ogBrandMarkMask ogCachedGlyph
)

// drawBrandMark draws the [e] geometric citation-bracket mark matching
// web/templates/partials.tmpl (<svg class="brand-mark" viewBox="0 0 32 32">).
func drawBrandMark(dst *image.Paletted, ox, oy, size float64, rampBase uint8) {
	ogBrandMarkOnce.Do(func() {
		s := size / 32.0
		sw := math.Max(2.2, 2.4*s)
		segs := []ogSeg{
			{10, 5, 5, 5}, {5, 5, 5, 27}, {5, 27, 10, 27},
			{22, 5, 27, 5}, {27, 5, 27, 27}, {27, 27, 22, 27},
			{11.5, 16, 20.5, 16},
		}
		segs = append(segs, arcSegs(16, 16, 4.5, 4.5, 0, -315, 18)...)
		ogBrandMarkMask = rasterizeSegmentsMask(segs, s, sw)
	})
	if ogBrandMarkMask.mask != nil {
		blendMaskPaletted(dst, ogBrandMarkMask.mask, int(math.Round(ox))+ogBrandMarkMask.offX, int(math.Round(oy))+ogBrandMarkMask.offY, rampBase)
	}
}

// ---- Pure-Go anti-aliased vector stroke typography -------------------------

type ogSeg struct {
	x1, y1, x2, y2 float64
}

type ogSegBox struct {
	ogSeg
	minX, minY, maxX, maxY float64
}

type ogGlyph struct {
	advance float64
	segs    []ogSeg
}

type ogGlyphKey struct {
	r      rune
	size10 int // size * 10
	sw10   int // strokeWidth * 10
}

type ogCachedGlyph struct {
	mask *image.Alpha
	offX int
	offY int
}

var (
	ogGlyphs      = buildOGGlyphs()
	ogGlyphCacheM sync.RWMutex
	ogGlyphCache  = map[ogGlyphKey]ogCachedGlyph{}
)

func arcSegs(cx, cy, rx, ry, startDeg, endDeg float64, steps int) []ogSeg {
	out := make([]ogSeg, 0, steps)
	for i := 0; i < steps; i++ {
		a0 := (startDeg + (endDeg-startDeg)*float64(i)/float64(steps)) * math.Pi / 180.0
		a1 := (startDeg + (endDeg-startDeg)*float64(i+1)/float64(steps)) * math.Pi / 180.0
		out = append(out, ogSeg{
			x1: cx + rx*math.Cos(a0),
			y1: cy + ry*math.Sin(a0),
			x2: cx + rx*math.Cos(a1),
			y2: cy + ry*math.Sin(a1),
		})
	}
	return out
}

func polySegs(pts ...float64) []ogSeg {
	out := make([]ogSeg, 0, len(pts)/2-1)
	for i := 0; i+3 < len(pts); i += 2 {
		out = append(out, ogSeg{pts[i], pts[i+1], pts[i+2], pts[i+3]})
	}
	return out
}

func joinSegs(parts ...[]ogSeg) []ogSeg {
	var out []ogSeg
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func normalizeOGRune(r rune) rune {
	if _, ok := ogGlyphs[r]; ok {
		return r
	}
	switch r {
	case 'È', 'Ê', 'Ë':
		return 'É'
	case 'è', 'ê', 'ë':
		return 'é'
	case 'Á', 'À', 'Â', 'Ä':
		return 'A'
	case 'á', 'à', 'â', 'ä':
		return 'a'
	case 'Ó', 'Ò', 'Ô', 'Ö':
		return 'O'
	case 'ó', 'ò', 'ô', 'ö':
		return 'o'
	case 'Ú', 'Ù', 'Û', 'Ü':
		return 'U'
	case 'ú', 'ù', 'û', 'ü':
		return 'u'
	case 'Í', 'Ì', 'Î', 'Ï':
		return 'I'
	case 'í', 'ì', 'î', 'ï':
		return 'i'
	case 'Ñ':
		return 'N'
	case 'ñ':
		return 'n'
	case '‘', '’':
		return '\''
	case '“', '”':
		return '"'
	case '\u00a0', '\t', '\n', '\r':
		return ' '
	}
	if unicode.IsSpace(r) {
		return ' '
	}
	return '·'
}

func lookupGlyph(r rune) ogGlyph {
	nr := normalizeOGRune(r)
	if g, ok := ogGlyphs[nr]; ok {
		return g
	}
	return ogGlyphs['·']
}

func measureText(s string, size, tracking float64) float64 {
	runes := []rune(s)
	if len(runes) == 0 {
		return 0
	}
	w := 0.0
	for i, r := range runes {
		g := lookupGlyph(r)
		w += g.advance * size
		if i < len(runes)-1 {
			w += tracking * size
		}
	}
	return w
}

func wrapText(text string, size, tracking, maxW float64, maxLines int) []string {
	lines, _ := wrapTextCheck(text, size, tracking, maxW, maxLines)
	return lines
}

func wrapTextCheck(text string, size, tracking, maxW float64, maxLines int) ([]string, bool) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil, false
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		cand := cur + " " + w
		if measureText(cand, size, tracking) <= maxW {
			cur = cand
			continue
		}
		lines = append(lines, cur)
		cur = w
	}
	lines = append(lines, cur)

	if len(lines) <= maxLines {
		// Check if any single word itself overflowed maxW.
		for _, l := range lines {
			if measureText(l, size, tracking) > maxW {
				return lines, true
			}
		}
		return lines, false
	}

	out := lines[:maxLines]
	last := out[maxLines-1]
	for len([]rune(last)) > 1 && measureText(last+" …", size, tracking) > maxW {
		if idx := strings.LastIndex(last, " "); idx > 0 {
			last = last[:idx]
		} else {
			rs := []rune(last)
			last = string(rs[:len(rs)-1])
		}
	}
	out[maxLines-1] = strings.TrimRight(last, " ,;:-") + " …"
	return out, true
}

func drawText(dst *image.Paletted, s string, x, y, size, strokeW, tracking float64, rampBase uint8) {
	penX := x
	for _, r := range s {
		nr := normalizeOGRune(r)
		g := lookupGlyph(nr)
		if len(g.segs) > 0 {
			cg := rasterizeGlyphCached(nr, g, size, strokeW)
			if cg.mask != nil {
				blendMaskPaletted(dst, cg.mask, int(math.Round(penX))+cg.offX, int(math.Round(y))+cg.offY, rampBase)
			}
		}
		penX += (g.advance + tracking) * size
	}
}

func rasterizeGlyphCached(r rune, g ogGlyph, size, strokeW float64) ogCachedGlyph {
	key := ogGlyphKey{
		r:      r,
		size10: int(math.Round(size * 10)),
		sw10:   int(math.Round(strokeW * 10)),
	}
	ogGlyphCacheM.RLock()
	if cg, ok := ogGlyphCache[key]; ok {
		ogGlyphCacheM.RUnlock()
		return cg
	}
	ogGlyphCacheM.RUnlock()

	cg := rasterizeSegmentsMask(g.segs, size, strokeW)
	ogGlyphCacheM.Lock()
	ogGlyphCache[key] = cg
	ogGlyphCacheM.Unlock()
	return cg
}

func rasterizeSegmentsMask(segs []ogSeg, scale, strokeW float64) ogCachedGlyph {
	if len(segs) == 0 {
		return ogCachedGlyph{}
	}
	half := strokeW / 2.0
	aa := 0.72
	outer := half + aa
	outerSq := outer * outer

	boxes := make([]ogSegBox, len(segs))
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, seg := range segs {
		x1, y1 := seg.x1*scale, seg.y1*scale
		x2, y2 := seg.x2*scale, seg.y2*scale
		bx0, bx1 := x1, x2
		if bx1 < bx0 {
			bx0, bx1 = bx1, bx0
		}
		by0, by1 := y1, y2
		if by1 < by0 {
			by0, by1 = by1, by0
		}
		boxes[i] = ogSegBox{
			ogSeg: ogSeg{x1, y1, x2, y2},
			minX:  bx0 - outer,
			maxX:  bx1 + outer,
			minY:  by0 - outer,
			maxY:  by1 + outer,
		}
		if bx0 < minX {
			minX = bx0
		}
		if bx1 > maxX {
			maxX = bx1
		}
		if by0 < minY {
			minY = by0
		}
		if by1 > maxY {
			maxY = by1
		}
	}

	pad := outer + 1.0
	x0 := int(math.Floor(minX - pad))
	y0 := int(math.Floor(minY - pad))
	x1 := int(math.Ceil(maxX + pad))
	y1 := int(math.Ceil(maxY + pad))
	w := x1 - x0
	h := y1 - y0
	if w <= 0 || h <= 0 {
		return ogCachedGlyph{}
	}

	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	invTwoAA := 1.0 / (2.0 * aa)

	for py := 0; py < h; py++ {
		fy := float64(y0+py) + 0.5
		rowOff := py * mask.Stride
		for px := 0; px < w; px++ {
			fx := float64(x0+px) + 0.5
			minSq := outerSq
			hit := false
			for i := range boxes {
				b := &boxes[i]
				if fx < b.minX || fx > b.maxX || fy < b.minY || fy > b.maxY {
					continue
				}
				dSq := distPointSegSq(fx, fy, b.ogSeg)
				if dSq < minSq {
					minSq = dSq
					hit = true
				}
			}
			if hit {
				cov := (outer - math.Sqrt(minSq)) * invTwoAA
				if cov > 1.0 {
					cov = 1.0
				} else if cov < 0.0 {
					cov = 0.0
				}
				mask.Pix[rowOff+px] = uint8(math.Round(cov * 255.0))
			}
		}
	}
	return ogCachedGlyph{mask: mask, offX: x0, offY: y0}
}

func blendMaskPaletted(dst *image.Paletted, mask *image.Alpha, ox, oy int, rampBase uint8) {
	mb := mask.Bounds()
	db := dst.Bounds()
	for my := 0; my < mb.Dy(); my++ {
		dy := oy + my
		if dy < db.Min.Y || dy >= db.Max.Y {
			continue
		}
		mRow := my * mask.Stride
		dRow := (dy - db.Min.Y) * dst.Stride
		for mx := 0; mx < mb.Dx(); mx++ {
			a := mask.Pix[mRow+mx]
			if a == 0 {
				continue
			}
			dx := ox + mx
			if dx < db.Min.X || dx >= db.Max.X {
				continue
			}
			level := uint8((uint32(a)*(ogRampSteps-1) + 127) / 255)
			if level == 0 {
				continue
			}
			off := dRow + (dx - db.Min.X)
			cur := dst.Pix[off]
			// Preserve maximum coverage when adjacent glyphs' anti-aliased fringes overlap.
			if cur >= rampBase && cur < rampBase+ogRampSteps {
				if existing := cur - rampBase; existing >= level {
					continue
				}
			}
			dst.Pix[off] = rampBase + level
		}
	}
}

func distPointSegSq(px, py float64, s ogSeg) float64 {
	vx := s.x2 - s.x1
	vy := s.y2 - s.y1
	wx := px - s.x1
	wy := py - s.y1
	c1 := vx*wx + vy*wy
	if c1 <= 0 {
		return wx*wx + wy*wy
	}
	c2 := vx*vx + vy*vy
	if c2 <= c1 {
		dx := px - s.x2
		dy := py - s.y2
		return dx*dx + dy*dy
	}
	t := c1 / c2
	dx := px - (s.x1 + t*vx)
	dy := py - (s.y1 + t*vy)
	return dx*dx + dy*dy
}

// buildOGGlyphs defines a crisp geometric sans-serif stroke typeface covering
// full Norwegian Latin-1 (A-Z, a-z, ÆØÅæøå, Éé, 0-9, punctuation, guillemets,
// dashes, and middot). Coordinates are normalized to cap-height 1.0 (top=0,
// baseline=1.0, x-height=0.34, descender=1.26).
func buildOGGlyphs() map[rune]ogGlyph {
	g := map[rune]ogGlyph{
		' ': {advance: 0.34},

		// Uppercase A-Z + Æ Ø Å É
		'A': {advance: 0.72, segs: joinSegs(polySegs(0.06, 1.0, 0.36, 0.0, 0.66, 1.0), polySegs(0.16, 0.68, 0.56, 0.68))},
		'B': {advance: 0.68, segs: joinSegs(
			polySegs(0.10, 1.0, 0.10, 0.0, 0.40, 0.0),
			arcSegs(0.40, 0.24, 0.20, 0.24, -90, 90, 10),
			polySegs(0.40, 0.48, 0.10, 0.48),
			polySegs(0.10, 0.48, 0.43, 0.48),
			arcSegs(0.43, 0.74, 0.21, 0.26, -90, 90, 10),
			polySegs(0.43, 1.0, 0.10, 1.0),
		)},
		'C': {advance: 0.70, segs: arcSegs(0.40, 0.50, 0.31, 0.50, -40, -320, 18)},
		'D': {advance: 0.72, segs: joinSegs(
			polySegs(0.10, 1.0, 0.10, 0.0, 0.34, 0.0),
			arcSegs(0.34, 0.50, 0.30, 0.50, -90, 90, 14),
			polySegs(0.34, 1.0, 0.10, 1.0),
		)},
		'E': {advance: 0.62, segs: joinSegs(
			polySegs(0.55, 0.0, 0.10, 0.0, 0.10, 1.0, 0.56, 1.0),
			polySegs(0.10, 0.48, 0.48, 0.48),
		)},
		'F': {advance: 0.58, segs: joinSegs(
			polySegs(0.52, 0.0, 0.10, 0.0, 0.10, 1.0),
			polySegs(0.10, 0.48, 0.46, 0.48),
		)},
		'G': {advance: 0.74, segs: joinSegs(
			arcSegs(0.41, 0.50, 0.32, 0.50, -35, -355, 20),
			polySegs(0.44, 0.54, 0.72, 0.54, 0.72, 1.0),
		)},
		'H': {advance: 0.72, segs: joinSegs(
			polySegs(0.10, 0.0, 0.10, 1.0),
			polySegs(0.62, 0.0, 0.62, 1.0),
			polySegs(0.10, 0.48, 0.62, 0.48),
		)},
		'I': {advance: 0.28, segs: polySegs(0.14, 0.0, 0.14, 1.0)},
		'J': {advance: 0.54, segs: joinSegs(
			polySegs(0.44, 0.0, 0.44, 0.74),
			arcSegs(0.25, 0.74, 0.19, 0.26, 0, 175, 10),
		)},
		'K': {advance: 0.68, segs: joinSegs(
			polySegs(0.10, 0.0, 0.10, 1.0),
			polySegs(0.60, 0.0, 0.10, 0.54),
			polySegs(0.25, 0.38, 0.62, 1.0),
		)},
		'L': {advance: 0.56, segs: polySegs(0.10, 0.0, 0.10, 1.0, 0.52, 1.0)},
		'M': {advance: 0.86, segs: polySegs(0.10, 1.0, 0.10, 0.0, 0.43, 0.72, 0.76, 0.0, 0.76, 1.0)},
		'N': {advance: 0.72, segs: polySegs(0.10, 1.0, 0.10, 0.0, 0.62, 1.0, 0.62, 0.0)},
		'O': {advance: 0.78, segs: arcSegs(0.39, 0.50, 0.31, 0.50, 0, 360, 22)},
		'P': {advance: 0.66, segs: joinSegs(
			polySegs(0.10, 1.0, 0.10, 0.0, 0.38, 0.0),
			arcSegs(0.38, 0.28, 0.22, 0.28, -90, 90, 12),
			polySegs(0.38, 0.56, 0.10, 0.56),
		)},
		'Q': {advance: 0.78, segs: joinSegs(
			arcSegs(0.39, 0.50, 0.31, 0.50, 0, 360, 22),
			polySegs(0.48, 0.76, 0.72, 1.06),
		)},
		'R': {advance: 0.68, segs: joinSegs(
			polySegs(0.10, 1.0, 0.10, 0.0, 0.38, 0.0),
			arcSegs(0.38, 0.27, 0.22, 0.27, -90, 90, 12),
			polySegs(0.38, 0.54, 0.10, 0.54),
			polySegs(0.36, 0.54, 0.62, 1.0),
		)},
		'S': {advance: 0.66, segs: joinSegs(
			arcSegs(0.34, 0.24, 0.24, 0.24, -20, -270, 14),
			arcSegs(0.33, 0.75, 0.25, 0.25, -90, 165, 14),
		)},
		'T': {advance: 0.62, segs: joinSegs(
			polySegs(0.04, 0.0, 0.58, 0.0),
			polySegs(0.31, 0.0, 0.31, 1.0),
		)},
		'U': {advance: 0.72, segs: joinSegs(
			polySegs(0.10, 0.0, 0.10, 0.68),
			arcSegs(0.36, 0.68, 0.26, 0.32, 180, 0, 12),
			polySegs(0.62, 0.68, 0.62, 0.0),
		)},
		'V': {advance: 0.70, segs: polySegs(0.06, 0.0, 0.35, 1.0, 0.64, 0.0)},
		'W': {advance: 0.94, segs: polySegs(0.06, 0.0, 0.26, 1.0, 0.47, 0.26, 0.68, 1.0, 0.88, 0.0)},
		'X': {advance: 0.68, segs: joinSegs(
			polySegs(0.08, 0.0, 0.60, 1.0),
			polySegs(0.60, 0.0, 0.08, 1.0),
		)},
		'Y': {advance: 0.66, segs: joinSegs(
			polySegs(0.06, 0.0, 0.33, 0.50, 0.60, 0.0),
			polySegs(0.33, 0.50, 0.33, 1.0),
		)},
		'Z': {advance: 0.64, segs: polySegs(0.08, 0.0, 0.58, 0.0, 0.08, 1.0, 0.58, 1.0)},
		'Æ': {advance: 0.98, segs: joinSegs(
			polySegs(0.06, 1.0, 0.46, 0.0, 0.90, 0.0),
			polySegs(0.46, 0.0, 0.46, 1.0, 0.90, 1.0),
			polySegs(0.20, 0.66, 0.46, 0.66),
			polySegs(0.46, 0.48, 0.82, 0.48),
		)},
		'Ø': {advance: 0.80, segs: joinSegs(
			arcSegs(0.40, 0.50, 0.31, 0.50, 0, 360, 22),
			polySegs(0.14, 1.06, 0.66, -0.06),
		)},
		'Å': {advance: 0.72, segs: joinSegs(
			polySegs(0.06, 1.0, 0.36, 0.0, 0.66, 1.0),
			polySegs(0.16, 0.68, 0.56, 0.68),
			arcSegs(0.36, -0.15, 0.09, 0.09, 0, 360, 12),
		)},
		'É': {advance: 0.62, segs: joinSegs(
			polySegs(0.55, 0.0, 0.10, 0.0, 0.10, 1.0, 0.56, 1.0),
			polySegs(0.10, 0.48, 0.48, 0.48),
			polySegs(0.28, -0.10, 0.44, -0.24),
		)},

		// Lowercase a-z + æ ø å é
		'a': {advance: 0.60, segs: joinSegs(
			arcSegs(0.30, 0.48, 0.21, 0.14, -150, 0, 10),
			polySegs(0.51, 0.48, 0.51, 1.0),
			arcSegs(0.28, 0.82, 0.21, 0.18, 0, 360, 16),
		)},
		'b': {advance: 0.62, segs: joinSegs(
			polySegs(0.10, 0.0, 0.10, 1.0),
			arcSegs(0.32, 0.67, 0.22, 0.33, 0, 360, 18),
		)},
		'c': {advance: 0.56, segs: arcSegs(0.32, 0.67, 0.24, 0.33, -38, -322, 16)},
		'd': {advance: 0.62, segs: joinSegs(
			polySegs(0.52, 0.0, 0.52, 1.0),
			arcSegs(0.30, 0.67, 0.22, 0.33, 0, 360, 18),
		)},
		'e': {advance: 0.58, segs: joinSegs(
			polySegs(0.07, 0.65, 0.52, 0.65),
			arcSegs(0.30, 0.67, 0.23, 0.33, 0, -315, 18),
		)},
		'f': {advance: 0.38, segs: joinSegs(
			polySegs(0.17, 1.0, 0.17, 0.18),
			arcSegs(0.29, 0.18, 0.12, 0.18, 180, 290, 8),
			polySegs(0.05, 0.36, 0.34, 0.36),
		)},
		'g': {advance: 0.62, segs: joinSegs(
			arcSegs(0.30, 0.66, 0.22, 0.32, 0, 360, 18),
			polySegs(0.52, 0.34, 0.52, 1.08),
			arcSegs(0.30, 1.08, 0.22, 0.20, 0, 160, 10),
		)},
		'h': {advance: 0.60, segs: joinSegs(
			polySegs(0.10, 0.0, 0.10, 1.0),
			arcSegs(0.31, 0.56, 0.21, 0.22, 180, 360, 10),
			polySegs(0.52, 0.56, 0.52, 1.0),
		)},
		'i': {advance: 0.26, segs: joinSegs(
			polySegs(0.13, 0.34, 0.13, 1.0),
			polySegs(0.13, 0.10, 0.13, 0.14),
		)},
		'j': {advance: 0.30, segs: joinSegs(
			polySegs(0.19, 0.34, 0.19, 1.12),
			arcSegs(0.08, 1.12, 0.11, 0.15, 0, 150, 8),
			polySegs(0.19, 0.10, 0.19, 0.14),
		)},
		'k': {advance: 0.56, segs: joinSegs(
			polySegs(0.10, 0.0, 0.10, 1.0),
			polySegs(0.50, 0.34, 0.10, 0.72),
			polySegs(0.24, 0.59, 0.52, 1.0),
		)},
		'l': {advance: 0.26, segs: polySegs(0.13, 0.0, 0.13, 1.0)},
		'm': {advance: 0.88, segs: joinSegs(
			polySegs(0.10, 0.34, 0.10, 1.0),
			arcSegs(0.27, 0.54, 0.17, 0.20, 180, 360, 10),
			polySegs(0.44, 0.54, 0.44, 1.0),
			arcSegs(0.61, 0.54, 0.17, 0.20, 180, 360, 10),
			polySegs(0.78, 0.54, 0.78, 1.0),
		)},
		'n': {advance: 0.60, segs: joinSegs(
			polySegs(0.10, 0.34, 0.10, 1.0),
			arcSegs(0.31, 0.56, 0.21, 0.22, 180, 360, 10),
			polySegs(0.52, 0.56, 0.52, 1.0),
		)},
		'o': {advance: 0.62, segs: arcSegs(0.31, 0.67, 0.24, 0.33, 0, 360, 18)},
		'p': {advance: 0.62, segs: joinSegs(
			polySegs(0.10, 0.34, 0.10, 1.28),
			arcSegs(0.32, 0.67, 0.22, 0.33, 0, 360, 18),
		)},
		'q': {advance: 0.62, segs: joinSegs(
			polySegs(0.52, 0.34, 0.52, 1.28),
			arcSegs(0.30, 0.67, 0.22, 0.33, 0, 360, 18),
		)},
		'r': {advance: 0.40, segs: joinSegs(
			polySegs(0.11, 0.34, 0.11, 1.0),
			arcSegs(0.28, 0.52, 0.17, 0.18, 180, 290, 8),
		)},
		's': {advance: 0.54, segs: joinSegs(
			arcSegs(0.27, 0.50, 0.19, 0.16, -20, -270, 12),
			arcSegs(0.27, 0.83, 0.20, 0.17, -90, 165, 12),
		)},
		't': {advance: 0.38, segs: joinSegs(
			polySegs(0.17, 0.10, 0.17, 0.84),
			arcSegs(0.28, 0.84, 0.11, 0.16, 180, 80, 8),
			polySegs(0.05, 0.36, 0.33, 0.36),
		)},
		'u': {advance: 0.60, segs: joinSegs(
			polySegs(0.10, 0.34, 0.10, 0.78),
			arcSegs(0.31, 0.78, 0.21, 0.22, 180, 0, 10),
			polySegs(0.52, 0.34, 0.52, 1.0),
		)},
		'v': {advance: 0.56, segs: polySegs(0.06, 0.34, 0.28, 1.0, 0.50, 0.34)},
		'w': {advance: 0.82, segs: polySegs(0.06, 0.34, 0.22, 1.0, 0.41, 0.48, 0.60, 1.0, 0.76, 0.34)},
		'x': {advance: 0.54, segs: joinSegs(
			polySegs(0.07, 0.34, 0.47, 1.0),
			polySegs(0.47, 0.34, 0.07, 1.0),
		)},
		'y': {advance: 0.56, segs: joinSegs(
			polySegs(0.06, 0.34, 0.29, 0.96),
			polySegs(0.50, 0.34, 0.16, 1.28),
		)},
		'z': {advance: 0.52, segs: polySegs(0.07, 0.34, 0.46, 0.34, 0.07, 1.0, 0.46, 1.0)},
		'æ': {advance: 0.88, segs: joinSegs(
			arcSegs(0.27, 0.47, 0.18, 0.13, -150, 0, 9),
			polySegs(0.45, 0.47, 0.45, 1.0),
			arcSegs(0.25, 0.82, 0.19, 0.18, 0, 360, 14),
			polySegs(0.45, 0.65, 0.82, 0.65),
			arcSegs(0.64, 0.67, 0.19, 0.33, 0, -315, 16),
		)},
		'ø': {advance: 0.64, segs: joinSegs(
			arcSegs(0.32, 0.67, 0.24, 0.33, 0, 360, 18),
			polySegs(0.11, 1.06, 0.53, 0.28),
		)},
		'å': {advance: 0.60, segs: joinSegs(
			arcSegs(0.30, 0.48, 0.21, 0.14, -150, 0, 10),
			polySegs(0.51, 0.48, 0.51, 1.0),
			arcSegs(0.28, 0.82, 0.21, 0.18, 0, 360, 16),
			arcSegs(0.31, 0.13, 0.085, 0.085, 0, 360, 12),
		)},
		'é': {advance: 0.58, segs: joinSegs(
			polySegs(0.07, 0.65, 0.52, 0.65),
			arcSegs(0.30, 0.67, 0.23, 0.33, 0, -315, 18),
			polySegs(0.24, 0.18, 0.39, 0.04),
		)},

		// Digits 0-9
		'0': {advance: 0.64, segs: arcSegs(0.32, 0.50, 0.24, 0.50, 0, 360, 20)},
		'1': {advance: 0.50, segs: joinSegs(
			polySegs(0.14, 0.20, 0.30, 0.0, 0.30, 1.0),
			polySegs(0.12, 1.0, 0.46, 1.0),
		)},
		'2': {advance: 0.62, segs: joinSegs(
			arcSegs(0.31, 0.26, 0.22, 0.26, -165, 30, 14),
			polySegs(0.50, 0.39, 0.09, 1.0, 0.54, 1.0),
		)},
		'3': {advance: 0.62, segs: joinSegs(
			arcSegs(0.30, 0.24, 0.22, 0.24, -155, 90, 14),
			arcSegs(0.30, 0.74, 0.24, 0.26, -90, 160, 14),
		)},
		'4': {advance: 0.64, segs: joinSegs(
			polySegs(0.46, 1.0, 0.46, 0.0, 0.08, 0.68, 0.58, 0.68),
		)},
		'5': {advance: 0.62, segs: joinSegs(
			polySegs(0.51, 0.0, 0.14, 0.0, 0.11, 0.46),
			arcSegs(0.31, 0.71, 0.23, 0.29, -125, 155, 16),
		)},
		'6': {advance: 0.62, segs: joinSegs(
			arcSegs(0.33, 0.50, 0.24, 0.50, -45, -180, 12),
			arcSegs(0.32, 0.70, 0.23, 0.30, 0, 360, 18),
		)},
		'7': {advance: 0.60, segs: polySegs(0.08, 0.0, 0.54, 0.0, 0.22, 1.0)},
		'8': {advance: 0.62, segs: joinSegs(
			arcSegs(0.31, 0.24, 0.20, 0.24, 0, 360, 16),
			arcSegs(0.31, 0.74, 0.23, 0.26, 0, 360, 18),
		)},
		'9': {advance: 0.62, segs: joinSegs(
			arcSegs(0.30, 0.30, 0.23, 0.30, 0, 360, 18),
			arcSegs(0.29, 0.50, 0.24, 0.50, 0, 135, 12),
		)},

		// Punctuation & Norwegian editorial typography
		'.': {advance: 0.26, segs: polySegs(0.13, 0.94, 0.13, 0.98)},
		',': {advance: 0.28, segs: polySegs(0.15, 0.92, 0.11, 1.14)},
		':': {advance: 0.28, segs: joinSegs(polySegs(0.14, 0.42, 0.14, 0.46), polySegs(0.14, 0.94, 0.14, 0.98))},
		';': {advance: 0.28, segs: joinSegs(polySegs(0.14, 0.42, 0.14, 0.46), polySegs(0.15, 0.92, 0.11, 1.14))},
		'!': {advance: 0.28, segs: joinSegs(polySegs(0.14, 0.0, 0.14, 0.72), polySegs(0.14, 0.94, 0.14, 0.98))},
		'?': {advance: 0.56, segs: joinSegs(
			arcSegs(0.28, 0.24, 0.20, 0.24, -170, 55, 14),
			polySegs(0.39, 0.44, 0.28, 0.58, 0.28, 0.72),
			polySegs(0.28, 0.94, 0.28, 0.98),
		)},
		'-': {advance: 0.40, segs: polySegs(0.08, 0.58, 0.32, 0.58)},
		'−': {advance: 0.54, segs: polySegs(0.08, 0.56, 0.46, 0.56)},
		'–': {advance: 0.58, segs: polySegs(0.07, 0.56, 0.51, 0.56)},
		'—': {advance: 0.84, segs: polySegs(0.06, 0.56, 0.78, 0.56)},
		'·': {advance: 0.34, segs: polySegs(0.17, 0.52, 0.17, 0.56)},
		'«': {advance: 0.58, segs: joinSegs(
			polySegs(0.28, 0.40, 0.10, 0.62, 0.28, 0.84),
			polySegs(0.48, 0.40, 0.30, 0.62, 0.48, 0.84),
		)},
		'»': {advance: 0.58, segs: joinSegs(
			polySegs(0.10, 0.40, 0.28, 0.62, 0.10, 0.84),
			polySegs(0.30, 0.40, 0.48, 0.62, 0.30, 0.84),
		)},
		'"':  {advance: 0.42, segs: joinSegs(polySegs(0.14, 0.04, 0.14, 0.26), polySegs(0.28, 0.04, 0.28, 0.26))},
		'\'': {advance: 0.24, segs: polySegs(0.12, 0.04, 0.12, 0.26)},
		'(':  {advance: 0.36, segs: arcSegs(0.32, 0.52, 0.20, 0.62, 115, 245, 12)},
		')':  {advance: 0.36, segs: arcSegs(0.04, 0.52, 0.20, 0.62, -65, 65, 12)},
		'[':  {advance: 0.36, segs: polySegs(0.28, -0.04, 0.12, -0.04, 0.12, 1.08, 0.28, 1.08)},
		']':  {advance: 0.36, segs: polySegs(0.08, -0.04, 0.24, -0.04, 0.24, 1.08, 0.08, 1.08)},
		'/':  {advance: 0.48, segs: polySegs(0.40, 0.0, 0.08, 1.04)},
		'+':  {advance: 0.56, segs: joinSegs(polySegs(0.08, 0.56, 0.48, 0.56), polySegs(0.28, 0.36, 0.28, 0.76))},
		'%': {advance: 0.78, segs: joinSegs(
			polySegs(0.66, 0.04, 0.12, 0.98),
			arcSegs(0.21, 0.22, 0.12, 0.16, 0, 360, 12),
			arcSegs(0.57, 0.80, 0.12, 0.16, 0, 360, 12),
		)},
		'&': {advance: 0.72, segs: joinSegs(
			arcSegs(0.32, 0.20, 0.15, 0.18, 0, 360, 14),
			arcSegs(0.30, 0.74, 0.21, 0.25, 45, 315, 16),
			polySegs(0.21, 0.34, 0.62, 1.0),
			polySegs(0.56, 0.54, 0.42, 0.92),
		)},
		'…': {advance: 0.64, segs: joinSegs(
			polySegs(0.12, 0.94, 0.12, 0.98),
			polySegs(0.32, 0.94, 0.32, 0.98),
			polySegs(0.52, 0.94, 0.52, 0.98),
		)},
	}
	return g
}
