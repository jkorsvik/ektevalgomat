package server

import (
	"encoding/json"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/internal/data"
	"github.com/jkorsvik/ektevalgomat/internal/scoring"
	"github.com/jkorsvik/ektevalgomat/web"
)

func TestQuizPayloadIncludesLivePartyReceiptsForAllNineParties(t *testing.T) {
	payload := buildQuizPayload(data.Store)
	if len(payload.Parties) != len(data.Store.Parties) || len(payload.Parties) != 9 {
		t.Fatalf("payload.Parties len = %d, want 9", len(payload.Parties))
	}

	years := data.FinanceYears()
	if len(years) == 0 {
		t.Fatal("data.FinanceYears() returned no years")
	}
	latestYearStr := years[len(years)-1]
	wantFinanceYear, err := strconv.Atoi(latestYearStr)
	if err != nil {
		t.Fatalf("parse latest finance year %q: %v", latestYearStr, err)
	}

	wantLobby := map[string]string{
		"rodt": "for",
		"sv":   "for",
		"v":    "for",
		"mdg":  "for",
		"ap":   "mot",
		"h":    "mot",
		"sp":   "mot",
		"frp":  "mot",
		"krf":  "mot",
	}

	budgetFrames := data.BudgetFrames2027Data()
	votedForRamme := map[string]bool{}
	for _, vp := range budgetFrames.Vote.Parties {
		if vp.For > 0 {
			votedForRamme[vp.Party] = true
		}
	}
	partyCols := map[string]bool{}
	for _, col := range budgetFrames.Columns {
		if col.Kind == "party" && col.Party != "" {
			partyCols[col.Party] = true
		}
	}
	vedtattChange := formatMrdRounded(budgetFrames.Totals.Values["vedtatt"].ChangeKr) + " mrd. kr"
	dotDecimal := regexp.MustCompile(`[0-9]\.[0-9]`)

	byID := make(map[string]quizParty, len(payload.Parties))
	for _, p := range payload.Parties {
		byID[p.ID] = p
		if p.Receipts == nil {
			t.Fatalf("party %s has nil Receipts", p.ID)
		}
		rec := p.Receipts

		// 1. SSB finance checks
		f, ok := data.FinanceFor(p.ID, latestYearStr)
		if !ok {
			t.Fatalf("data.FinanceFor(%q, %q) missing", p.ID, latestYearStr)
		}
		if rec.FinanceYear != wantFinanceYear {
			t.Errorf("%s: FinanceYear = %d, want %d", p.ID, rec.FinanceYear, wantFinanceYear)
		}
		wantMill := kronerMill(f.Income)
		if rec.IncomeMill != wantMill {
			t.Errorf("%s: IncomeMill = %q, want %q", p.ID, rec.IncomeMill, wantMill)
		}
		if strings.Contains(rec.IncomeMill, ".") || !strings.Contains(rec.IncomeMill, ",") {
			t.Errorf("%s: IncomeMill = %q, want Norwegian comma decimal", p.ID, rec.IncomeMill)
		}
		wantState := int(math.Round(f.StateShare()))
		wantContrib := int(math.Round(f.ContributionShare()))
		if rec.StateSharePct != wantState {
			t.Errorf("%s: StateSharePct = %d, want %d", p.ID, rec.StateSharePct, wantState)
		}
		if rec.ContribSharePct != wantContrib {
			t.Errorf("%s: ContribSharePct = %d, want %d", p.ID, rec.ContribSharePct, wantContrib)
		}
		if rec.StateSharePct <= 0 || rec.StateSharePct >= 100 {
			t.Errorf("%s: StateSharePct = %d out of expected range", p.ID, rec.StateSharePct)
		}
		if rec.ContribSharePct <= 0 || rec.ContribSharePct >= 100 {
			t.Errorf("%s: ContribSharePct = %d out of expected range", p.ID, rec.ContribSharePct)
		}

		// 2. utsagn-01 lobby vote checks (live + pinned split)
		cell := scoring.ComputeCell(data.Store, "utsagn-01", p.ID)
		if cell.PartyPosition == nil {
			t.Fatalf("%s: utsagn-01 PartyPosition is nil", p.ID)
		}
		liveVote := ""
		if *cell.PartyPosition > 0 {
			liveVote = "for"
		} else if *cell.PartyPosition < 0 {
			liveVote = "mot"
		}
		if rec.LobbyVote != liveVote || rec.LobbyVote != wantLobby[p.ID] {
			t.Errorf("%s: LobbyVote = %q, want live=%q expected=%q", p.ID, rec.LobbyVote, liveVote, wantLobby[p.ID])
		}

		// 3. 2027 budget checks
		if partyCols[p.ID] {
			val, ok := budgetFrames.Totals.Values[p.ID]
			if !ok {
				t.Fatalf("%s: missing budget total value", p.ID)
			}
			wantChg := formatMrdRounded(val.ChangeKr) + " mrd. kr"
			if rec.Budget2027Change != wantChg {
				t.Errorf("%s: Budget2027Change = %q, want %q", p.ID, rec.Budget2027Change, wantChg)
			}
			if !strings.Contains(rec.Budget2027Label, "Eget alternativ") || !strings.Contains(rec.Budget2027Label, formatMrdRounded(val.ChangeKr)) {
				t.Errorf("%s: Budget2027Label = %q, want own alternative + %q", p.ID, rec.Budget2027Label, formatMrdRounded(val.ChangeKr))
			}
			if votedForRamme[p.ID] {
				if !strings.Contains(rec.Budget2027Label, "stemte for rammevedtaket") {
					t.Errorf("%s: Budget2027Label = %q, must note vote for rammevedtaket", p.ID, rec.Budget2027Label)
				}
			} else if strings.Contains(rec.Budget2027Label, "stemte for rammevedtaket") {
				t.Errorf("%s: Budget2027Label = %q, must NOT claim party voted for rammevedtaket", p.ID, rec.Budget2027Label)
			}
		} else {
			if rec.Budget2027Change != vedtattChange {
				t.Errorf("%s: Budget2027Change = %q, want %q", p.ID, rec.Budget2027Change, vedtattChange)
			}
			wantLabel := "Stemte for rammevedtaket (" + vedtattChange + " netto)"
			if rec.Budget2027Label != wantLabel {
				t.Errorf("%s: Budget2027Label = %q, want %q", p.ID, rec.Budget2027Label, wantLabel)
			}
		}
		if dotDecimal.MatchString(rec.Budget2027Change) || dotDecimal.MatchString(rec.Budget2027Label) {
			t.Errorf("%s: dot-decimal found in budget receipt: change=%q label=%q", p.ID, rec.Budget2027Change, rec.Budget2027Label)
		}
	}

	// Spot-check exact factual nuance for SV, MDG, Ap, FrP.
	if got := byID["sv"].Receipts.Budget2027Change; got != "−23,3 mrd. kr" {
		t.Errorf("sv Budget2027Change = %q, want −23,3 mrd. kr", got)
	}
	if got := byID["mdg"].Receipts.Budget2027Change; got != "−163,2 mrd. kr" {
		t.Errorf("mdg Budget2027Change = %q, want −163,2 mrd. kr", got)
	}
	if got := byID["ap"].Receipts.Budget2027Change; got != "+12,0 mrd. kr" {
		t.Errorf("ap Budget2027Change = %q, want +12,0 mrd. kr", got)
	}
	if got := byID["frp"].Receipts.Budget2027Change; got != "−2,4 mrd. kr" {
		t.Errorf("frp Budget2027Change = %q, want −2,4 mrd. kr", got)
	}

	// Valid JSON round-trip with expected field names.
	raw, err := payload.MarshalIndent()
	if err != nil {
		t.Fatalf("MarshalIndent: %v", err)
	}
	var decoded struct {
		Parties []struct {
			ID       string         `json:"id"`
			Receipts map[string]any `json:"receipts"`
		} `json:"parties"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal quizPayload JSON: %v", err)
	}
	wantKeys := []string{
		"finance_year", "income_mill", "state_share_pct", "contrib_share_pct",
		"lobby_vote", "budget_2027_label", "budget_2027_change",
	}
	for _, p := range decoded.Parties {
		if p.Receipts == nil {
			t.Fatalf("JSON party %s missing receipts object", p.ID)
		}
		for _, k := range wantKeys {
			if _, ok := p.Receipts[k]; !ok {
				t.Errorf("JSON party %s receipts missing key %q", p.ID, k)
			}
		}
	}
}

func TestResultatPageMountsMoneyReceiptsInReaderArc(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/resultat", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /resultat status = %d, want 200", w.Code)
	}
	body := w.Body.String()

	ranking := strings.Index(body, `id="quiz-root"`)
	money := strings.Index(body, `id="result-money-root"`)
	insights := strings.Index(body, `id="result-insights-root"`)
	tradeoff := strings.Index(body, `id="result-tradeoff-root"`)
	analysis := strings.Index(body, `id="analyse-root"`)
	breakdown := strings.Index(body, `id="result-breakdown-root"`)

	if money < 0 {
		t.Fatal("/resultat missing #result-money-root mount")
	}
	if !(ranking < money && money < insights && insights < tradeoff && tradeoff < analysis && analysis < breakdown) {
		t.Errorf("wrong /resultat mount order: ranking=%d money=%d insights=%d tradeoff=%d analysis=%d breakdown=%d",
			ranking, money, insights, tradeoff, analysis, breakdown)
	}
	if !strings.Contains(body, `rommet.css`) {
		t.Error("/resultat should load rommet.css for .rom-dot-* party dots")
	}
	if !strings.Contains(body, `"receipts"`) {
		t.Error("/resultat embedded payload missing receipts data")
	}
}

func TestQuizJSImplementsMoneyReceiptsAndTransparencyTrack(t *testing.T) {
	jsBytes, err := fs.ReadFile(web.Static, "static/js/quiz.js")
	if err != nil {
		t.Fatalf("read quiz.js: %v", err)
	}
	js := string(jsBytes)
	for _, want := range []string{
		`getElementById("result-money-root")`,
		`Sjekk dine topp-partier mot pengene`,
		`Følg pengene på tvers av alle ni partier`,
		`/folg-pengene`,
		`/penger`,
		`/utsagn/1`,
		`/budsjett#rammevedtak-2027`,
		`quiz-transparency`,
		`Åpenhet og penger (5 utsagn)`,
		`TRANSPARENCY_STATEMENT_IDS`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("web/static/js/quiz.js missing %q", want)
		}
	}
}

func TestQuizJSHandlesFiveStatementTransparencyResultAndCompletionBanner(t *testing.T) {
	jsBytes, err := fs.ReadFile(web.Static, "static/js/quiz.js")
	if err != nil {
		t.Fatalf("read quiz.js: %v", err)
	}
	js := string(jsBytes)
	for _, want := range []string{
		`var MIN_RANKING_N = 10;`,
		`Åpenhet og penger (5 av 5 utsagn)`,
		`Temabasert delresultat: basert kun på de 5 åpenhetsutsagnene.`,
		`result-scoped-banner`,
		`renderResultMoney(transpOverall)`,
		`quiz-complete-banner`,
		`Du har svart på alle `,
		`quiz-inline-back`,
		`result-money-inline`,
		`focusRegionHeading(qRegion)`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("web/static/js/quiz.js missing %q", want)
		}
	}
}
