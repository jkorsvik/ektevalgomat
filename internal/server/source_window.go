package server

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// stortingetFooterRE matches Stortinget's page footer boilerplate (and its
// immediately preceding navigation link) when captured at the tail of an
// archived source window. Stripped at display time only; the raw archived
// windows in internal/data/archive/ remain byte-for-byte untouched.
var stortingetFooterRE = regexp.MustCompile(`(?s)\s*(?:Gå til voteringsoversikten\s+)?(?:Stortinget\s+Postboks\s+1700|Ansvarlig\s+redaktør:).*$`)

// cleanSourceWindowDisplay prepares an archived source window for calm human
// reading inside <details> on /utsagn/* pages:
//  1. Normalizes line endings and trims surrounding whitespace.
//  2. Strips Stortinget's boilerplate page footer ("Stortinget Postboks 1700..."
//     / "Ansvarlig redaktør:") at display time.
//  3. Trims clipped leading/trailing mid-word fragments cleanly with "…".
func cleanSourceWindowDisplay(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	if stripped := strings.TrimSpace(stortingetFooterRE.ReplaceAllString(s, "")); stripped != "" {
		s = stripped
	}

	// Trim a clipped leading word fragment (archived windows often slice into
	// the middle of a word, e.g. "lfelle at det er ønskelig...").
	if r, _ := utf8.DecodeRuneInString(s); unicode.IsLower(r) {
		if idx := strings.IndexFunc(s, unicode.IsSpace); idx > 0 {
			rest := strings.TrimLeftFunc(s[idx:], unicode.IsSpace)
			if utf8.RuneCountInString(rest) >= 40 {
				s = "… " + rest
			}
		}
	}

	// Trim a clipped trailing word fragment when the window ends mid-sentence
	// or mid-word (e.g. "...som er ri").
	if last, _ := utf8.DecodeLastRuneInString(s); last != utf8.RuneError && !isWindowTerminalRune(last) {
		if idx := strings.LastIndexFunc(s, unicode.IsSpace); idx > 0 {
			head := strings.TrimRightFunc(s[:idx], unicode.IsSpace)
			if utf8.RuneCountInString(head) >= 40 {
				head = strings.TrimRight(head, ",;:-–—")
				head = strings.TrimRightFunc(head, unicode.IsSpace)
				s = head + " …"
			}
		}
	}

	return s
}

func isWindowTerminalRune(r rune) bool {
	switch r {
	case '.', '!', '?', '»', '"', '”', '’', ')', ']', '…':
		return true
	default:
		return false
	}
}
