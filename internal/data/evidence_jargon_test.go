package data

import (
	"regexp"
	"strings"
	"testing"
)

func TestNoInternalQAJargonInPublicEvidence(t *testing.T) {
	forbidden := []string{
		"human merge-qa",
		"merge-qa",
		"eieravgjørelse",
		"batchen gir cellen",
		"dobbeltsjekkes",
		"tools/autopilot",
		"loop-tracks.md",
		"position-scale.md",
		"position-scale-",
		"flipped_",
		"-polarity",
		"docs/",
		"tools/",
	}
	mdFilename := regexp.MustCompile(`(?i)\b[a-z0-9_-]+\.md\b`)
	todoMarker := regexp.MustCompile(`\b(?:TODO|FIXME)\b`)

	if len(Store.Evidence) == 0 {
		t.Fatal("no evidence loaded")
	}
	for _, e := range Store.Evidence {
		for _, field := range []struct {
			name, val string
		}{
			{"scan_summary", e.ScanSummary},
			{"claim_action", e.ClaimAction},
			{"context_note", e.ContextNote},
			{"verbatim_excerpt", e.VerbatimExcerpt},
			{"source_name", e.SourceName},
		} {
			lower := strings.ToLower(field.val)
			for _, term := range forbidden {
				if strings.Contains(lower, term) {
					t.Errorf("%s %s contains internal QA jargon/token %q", e.ID, field.name, term)
				}
			}
			if match := mdFilename.FindString(field.val); match != "" {
				t.Errorf("%s %s contains internal markdown filename %q", e.ID, field.name, match)
			}
			if match := todoMarker.FindString(field.val); match != "" {
				t.Errorf("%s %s contains internal marker %q", e.ID, field.name, match)
			}
		}
	}
}

func TestNoRawInternalEvidenceIDsInPublicFields(t *testing.T) {
	rawID := regexp.MustCompile(`\bev-\d{4}-`)
	if len(Store.Evidence) == 0 {
		t.Fatal("no evidence loaded")
	}
	for _, e := range Store.Evidence {
		for _, field := range []struct {
			name, val string
		}{
			{"context_note", e.ContextNote},
			{"claim_action", e.ClaimAction},
			{"scan_summary", e.ScanSummary},
		} {
			if match := rawID.FindString(field.val); match != "" {
				t.Errorf("%s %s leaks raw internal evidence ID prefix %q", e.ID, field.name, match)
			}
		}
	}
}

func TestEditorialNeutralityRegressions(t *testing.T) {
	// FrP utsagn-12 (2025) must quote FrP's own committee remark/proposal, not
	// Rødt's attack on FrP.
	var frp12 *Evidence
	for i := range Store.Evidence {
		if Store.Evidence[i].ID == "ev-2025-06-05-frp-stroemprismakspris-mot" {
			frp12 = &Store.Evidence[i]
			break
		}
	}
	if frp12 == nil {
		t.Fatal("missing ev-2025-06-05-frp-stroemprismakspris-mot")
	}
	if strings.Contains(frp12.VerbatimExcerpt, "Komiteens medlem fra Rødt") {
		t.Errorf("ev-2025-06-05-frp-stroemprismakspris-mot verbatim_excerpt quotes Rødt instead of FrP: %q", frp12.VerbatimExcerpt)
	}
	if !strings.Contains(frp12.VerbatimExcerpt, "Fremskrittspartiet") {
		t.Errorf("ev-2025-06-05-frp-stroemprismakspris-mot verbatim_excerpt should quote FrP's own text: %q", frp12.VerbatimExcerpt)
	}

	// Statement 1 (Lobbyregister) practical_stakes.uenig must state both the
	// practical consequence and the steel-manned open-access rationale.
	stmt1, ok := Store.Statement("utsagn-01")
	if !ok {
		t.Fatal("missing utsagn-01")
	}
	if stmt1.PracticalStakes == nil {
		t.Fatal("utsagn-01 missing practical_stakes")
	}
	uenig := strings.ToLower(stmt1.PracticalStakes.Uenig)
	if strings.Contains(uenig, "uten at noen utenfor møtet vet at det skjedde") {
		t.Errorf("utsagn-01 practical_stakes.uenig still uses one-sided framing: %q", stmt1.PracticalStakes.Uenig)
	}
	if !strings.Contains(uenig, "registreringsplikt") || !strings.Contains(uenig, "offentlighetslov") {
		t.Errorf("utsagn-01 practical_stakes.uenig must state both no mandatory registration duty and open-access rationale (offentlighetslov): %q", stmt1.PracticalStakes.Uenig)
	}
}
