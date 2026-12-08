package data

import (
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
	}
	if len(Store.Evidence) == 0 {
		t.Fatal("no evidence loaded")
	}
	for _, e := range Store.Evidence {
		for _, field := range []struct {
			name, val string
		}{
			{"context_note", e.ContextNote},
			{"scan_summary", e.ScanSummary},
		} {
			lower := strings.ToLower(field.val)
			for _, term := range forbidden {
				if strings.Contains(lower, term) {
					t.Errorf("%s %s contains internal QA jargon %q", e.ID, field.name, term)
				}
			}
		}
	}
}
