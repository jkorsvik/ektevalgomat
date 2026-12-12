package data

import (
	"regexp"
	"strings"
	"testing"
)

var sessionPattern = regexp.MustCompile(`^no-\d{4}-\d{4}$`)

// The audits index merges Riksrevisjonen's listing page with Stortinget's 2026-2027
// Dokument 3 audit cases, deduplicated cleanly with partial coverage kept visible.
func TestAuditsIndexIsUsable(t *testing.T) {
	reports := AuditReports()
	if len(Audits()) != len(reports) {
		t.Fatalf("Audits() len %d != AuditReports() len %d", len(Audits()), len(reports))
	}
	if len(reports) < 15 || len(reports) > 50 {
		t.Fatalf("%d reports: expected merged Riksrevisjonen + 2026-2027 Dokument 3 corpus (15..50)", len(reports))
	}
	seen := map[string]bool{}
	rrCount, stortingCount, dec2026 := 0, 0, 0
	for _, r := range reports {
		if r.Title == "" {
			t.Errorf("%s has no title", r.URL)
		}
		if r.URL == "" || seen[r.URL] {
			t.Errorf("missing or duplicate url %q", r.URL)
		}
		seen[r.URL] = true
		if _, err := AuditPublishedDate(r); err != nil {
			t.Errorf("%s: published %q is not an ISO date: %v", r.URL, r.Published, err)
		}
		if !sessionPattern.MatchString(r.Session) {
			t.Errorf("%s: session %q is not no-YYYY-YYYY", r.URL, r.Session)
		}
		if strings.HasPrefix(r.URL, "https://www.riksrevisjonen.no/rapporter-mappe/") {
			rrCount++
		} else if strings.HasPrefix(r.URL, "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=") {
			stortingCount++
		} else {
			t.Errorf("unexpected audit report URL %q", r.URL)
		}
		if r.Session == "no-2026-2027" && r.Published >= "2026-12-08" {
			dec2026++
		}
	}
	if rrCount < 5 {
		t.Errorf("only %d riksrevisjonen.no reports in index", rrCount)
	}
	if stortingCount < 5 {
		t.Errorf("only %d Stortinget Dokument 3 reports in index (expected 2026-2027 Dokument 3 ingestion)", stortingCount)
	}
	if dec2026 == 0 {
		t.Error("no 2026-2027 audit reports dated >= 2026-12-08 found")
	}
}

// Newest first is part of the contract, so a page renders deterministically.
func TestAuditsAreOrderedNewestFirst(t *testing.T) {
	reports := AuditReports()
	for i := 1; i < len(reports); i++ {
		prev, err1 := AuditPublishedDate(reports[i-1])
		cur, err2 := AuditPublishedDate(reports[i])
		if err1 != nil || err2 != nil {
			t.Fatalf("unparseable date at %d", i)
		}
		if cur.After(prev) {
			t.Errorf("%s is newer than %s but listed after it", reports[i].Published, reports[i-1].Published)
		}
	}
}

// The partial coverage must be discoverable from the data, not only from a comment
// in the builder. A caller that treats this index as the full archive is wrong, and
// the index has to be able to say so.
func TestAuditArchiveLimitationIsRecorded(t *testing.T) {
	refusal, ok := AuditArchiveRefusal()
	if !ok {
		t.Fatal("no archive limitation recorded: the index would read as the complete archive")
	}
	if len(refusal.Reason) < 40 {
		t.Errorf("limitation reason is too thin: %q", refusal.Reason)
	}
	if len(refusal.Attempts) < 3 {
		t.Errorf("only %d attempts recorded", len(refusal.Attempts))
	}
	for _, a := range refusal.Attempts {
		if len(a) == 0 {
			t.Error("empty attempt record")
		}
	}
}

func TestAuditsCarryProvenanceAndSayWhatTheyAreNot(t *testing.T) {
	name, url, retrieved, note := AuditsSourceInfo()
	if name == "" || url == "" || retrieved == "" {
		t.Errorf("incomplete provenance: %q %q %q", name, url, retrieved)
	}
	if !contains(note, "not the whole archive") {
		t.Errorf("source note does not state the coverage limit: %q", note)
	}
	latest, ok := LatestAudit()
	if !ok {
		t.Fatal("no latest report")
	}
	if latest.Published != AuditReports()[0].Published {
		t.Errorf("LatestAudit returned %s, the list starts at %s", latest.Published, AuditReports()[0].Published)
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
