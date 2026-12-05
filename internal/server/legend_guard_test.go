package server

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/jkorsvik/ektevalgomat/web"
)

// TestEvidenceLegendMatchesMetodeSource ensures the client-side result legend
// in #ektevalgomat-data comes from the server payload matching /metode's tier
// hierarchy, and never regresses to claiming klasse B is a party programme.
func TestEvidenceLegendMatchesMetodeSource(t *testing.T) {
	h := newTestServer()
	re := regexp.MustCompile(`(?s)<script id="ektevalgomat-data" type="application/json">(.*?)</script>`)

	wantLabels := []string{
		"●●● Sterk",
		"●●○ Moderat",
		"●○○ Svak",
		"○○○ Ingen kodet posisjon",
		"Ingen evidens innhentet ennå",
	}

	for _, path := range []string{"/", "/resultat"} {
		body := bodyOf(t, h, path)
		m := re.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("%s: missing #ektevalgomat-data JSON script tag", path)
		}

		var payload struct {
			EvidenceLegend []struct {
				Label string `json:"label"`
				Text  string `json:"text"`
			} `json:"evidence_legend"`
		}
		if err := json.Unmarshal([]byte(m[1]), &payload); err != nil {
			t.Fatalf("%s: unmarshal #ektevalgomat-data: %v", path, err)
		}

		if len(payload.EvidenceLegend) != len(wantLabels) {
			t.Fatalf("%s: evidence_legend has %d entries, want %d", path, len(payload.EvidenceLegend), len(wantLabels))
		}

		byLabel := make(map[string]string, len(payload.EvidenceLegend))
		for i, entry := range payload.EvidenceLegend {
			if entry.Label != wantLabels[i] {
				t.Errorf("%s: evidence_legend[%d].label = %q, want %q", path, i, entry.Label, wantLabels[i])
			}
			if strings.TrimSpace(entry.Text) == "" {
				t.Errorf("%s: evidence_legend[%d] (%q) has empty text", path, i, entry.Label)
			}
			byLabel[entry.Label] = entry.Text
		}

		moderat := byLabel["●●○ Moderat"]
		if !strings.Contains(moderat, "klasse B") || !strings.Contains(moderat, "SSB") {
			t.Errorf("%s: Moderat legend %q must mention \"klasse B\" and \"SSB\"", path, moderat)
		}
		if strings.Contains(strings.ToLower(moderat), "program") {
			t.Errorf("%s: Moderat legend %q must NEVER contain \"program\"", path, moderat)
		}

		svak := byLabel["●○○ Svak"]
		if !strings.Contains(svak, "partiprogram") {
			t.Errorf("%s: Svak legend %q must mention \"partiprogram\"", path, svak)
		}
	}

	js, err := fs.ReadFile(web.Static, "static/js/quiz.js")
	if err != nil {
		t.Fatalf("read quiz.js: %v", err)
	}
	if strings.Contains(string(js), "partiets eget program") {
		t.Errorf("web/static/js/quiz.js must not contain \"partiets eget program\"")
	}
}
