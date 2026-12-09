package server

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/web"
)

func TestResultPageFollowsNaturalReaderArc(t *testing.T) {
	body := bodyOf(t, newTestServer(), "/resultat")
	ranking := strings.Index(body, `id="quiz-root"`)
	insights := strings.Index(body, `id="result-insights-root"`)
	tradeoff := strings.Index(body, `id="result-tradeoff-root"`)
	analysis := strings.Index(body, `id="analyse-root"`)
	breakdown := strings.Index(body, `id="result-breakdown-root"`)
	if ranking < 0 || insights < 0 || tradeoff < 0 || analysis < 0 || breakdown < 0 {
		t.Fatalf("missing result mounts: ranking=%d insights=%d tradeoff=%d analysis=%d breakdown=%d",
			ranking, insights, tradeoff, analysis, breakdown)
	}
	if !(ranking < insights && insights < tradeoff && tradeoff < analysis && analysis < breakdown) {
		t.Errorf("wrong result order (want ranking < insights < tradeoff < analysis < breakdown): ranking=%d insights=%d tradeoff=%d analysis=%d breakdown=%d",
			ranking, insights, tradeoff, analysis, breakdown)
	}
}

func TestResultPageCollapsesStatementBreakdown(t *testing.T) {
	jsBytes, err := fs.ReadFile(web.Static, "static/js/quiz.js")
	if err != nil {
		t.Fatalf("read quiz.js: %v", err)
	}
	js := string(jsBytes)
	for _, want := range []string{
		`result-breakdown-details`,
		`Se alle utsagn og kilder (`,
		`getElementById("result-tradeoff-root")`,
		`getElementById("result-breakdown-root")`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("web/static/js/quiz.js missing %q", want)
		}
	}
}
