package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// TestEveryColourComesFromAToken makes the brand rule a tested property of
// the shipped CSS, not just a comment. The rule, written in style.css's
// :root during the 2026-10-02 "Civic Ledger" pass, says red and green stay
// out entirely because they read as a verdict.
//
// It drifted anyway. The 2027 budget page (2026-10-12) coloured its change
// column green and red, and nothing noticed, because a rule with no gate is
// a comment and comments do not fail. This is that gate: every colour is
// either a token in :root, or a documented exception.
//
// The one exception is #000 inside a mask gradient, where the value is an
// alpha channel rather than a colour the reader ever sees.
func TestEveryColourComesFromAToken(t *testing.T) {
	hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	rootBlock := regexp.MustCompile(`(?s):root\s*\{.*?\}`)

	tokens := 0
	files := 0
	err := fs.WalkDir(Static, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, err := fs.ReadFile(Static, path)
		if err != nil {
			return err
		}
		files++
		body := string(b)
		tokens += len(hex.FindAllString(strings.Join(rootBlock.FindAllString(body, -1), "\n"), -1))

		// Skip every :root block; those are where colours are defined.
		// 2026-10-23: the dark theme added a second :root block inside
		// @media (prefers-color-scheme: dark). Reading only the first one
		// would have made the gate fail on any legitimate second theme,
		// which is not the rule it enforces — the rule is "every colour
		// is a token", not "there is exactly one block of tokens".
		rooted := rootBlock.ReplaceAllStringFunc(body, func(block string) string {
			return strings.Repeat("\n", strings.Count(block, "\n"))
		})
		for _, line := range strings.Split(rooted, "\n") {
			if !hex.MatchString(line) {
				continue
			}
			// A mask gradient's #000 is an alpha channel, not a colour.
			if strings.Contains(line, "mask") {
				continue
			}
			t.Errorf("%s: colour not from a token: %s", path, strings.TrimSpace(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Non-vacuity: the walk must actually have read the stylesheets, and the
	// token block must actually define colours, or this test proves nothing.
	if files == 0 {
		t.Fatal("no stylesheets were read, so the check proved nothing")
	}
	if tokens < 10 {
		t.Fatalf("only %d colour tokens found in :root, expected at least 10", tokens)
	}
}

// TestEverySizeComesFromAToken: the same rule for type and space. Before the
// 2026-10-13 scale pass the stylesheets carried 25 font sizes and 24 spacing
// values, and most of the difference between them was accidental: 0.8, 0.82
// and 0.85 meant one thing written three ways. Every one is now a step in
// :root, and this keeps a new raw value from creeping back in.
//
// Declarations that take no length (margin: 0 auto, gap: 0) are fine; the
// check only looks for a rem value.
func TestEverySizeComesFromAToken(t *testing.T) {
	rootBlock := regexp.MustCompile(`(?s):root\s*\{.*?\}`)
	sizeDecl := regexp.MustCompile(`(?m)(?:^|;|\{)\s*(font-size|margin|padding|gap)(?:-[a-z]+)?\s*:\s*([^;{}]+)`)
	rem := regexp.MustCompile(`[0-9.]+rem`)

	checked := 0
	files := 0
	err := fs.WalkDir(Static, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, err := fs.ReadFile(Static, path)
		if err != nil {
			return err
		}
		files++
		body := rootBlock.ReplaceAllString(string(b), "")
		for _, m := range sizeDecl.FindAllStringSubmatch(body, -1) {
			if !rem.MatchString(m[2]) {
				continue
			}
			checked++
			t.Errorf("%s: %s uses a raw rem value: %s", path, m[1], strings.TrimSpace(m[2]))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("no stylesheets were read, so the check proved nothing")
	}
	if checked != 0 {
		t.Fatalf("%d declarations still use a raw length", checked)
	}
}

// TestDarkThemeDefinesEveryToken keeps the second token block honest. A
// dark theme that forgets a token silently inherits the light value for
// that one property (a white card on a dark page, an accent that vanishes
// into the surface), and nothing else in the suite would notice. So: the
// dark block must define exactly the same custom-property names as the
// light one — no missing token, and no token invented only for dark.
func TestDarkThemeDefinesEveryToken(t *testing.T) {
	b, err := fs.ReadFile(Static, "static/css/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	rootBlocks := regexp.MustCompile(`(?s):root\s*\{(.*?)\}`).FindAllStringSubmatch(string(b), -1)
	if len(rootBlocks) != 2 {
		t.Fatalf("found %d :root blocks, want 2 (light and prefers-color-scheme dark)", len(rootBlocks))
	}
	// A token is a COLOUR token when its light value is a hex literal.
	// Type, space, family and width tokens are theme-independent on
	// purpose, so the dark block must not repeat them; it must repeat
	// every colour, exactly.
	tokenValue := regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+)\s*:\s*([^;]+);`)
	hexValue := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	values := func(block string) map[string]string {
		out := map[string]string{}
		for _, m := range tokenValue.FindAllStringSubmatch(block, -1) {
			out[m[1]] = strings.TrimSpace(m[2])
		}
		return out
	}
	light, dark := values(rootBlocks[0][1]), values(rootBlocks[1][1])
	colourTokens := 0
	for name, value := range light {
		if !hexValue.MatchString(value) {
			continue
		}
		colourTokens++
		dv, ok := dark[name]
		if !ok {
			t.Errorf("dark theme does not define %s, so it silently inherits the light colour %s", name, value)
			continue
		}
		if !hexValue.MatchString(dv) {
			t.Errorf("dark theme defines %s as %q, which is not a hex colour", name, dv)
		}
	}
	if colourTokens < 8 {
		t.Fatalf("only %d colour tokens found in the light theme; the check would prove nothing", colourTokens)
	}
	for name := range dark {
		if _, ok := light[name]; !ok {
			t.Errorf("dark theme defines %s, which the light theme does not; the two themes have drifted", name)
		}
	}
	t.Logf("light %d colour tokens, dark %d tokens", colourTokens, len(dark))
}

// TestNoNegativeVarSyntax rejects invalid CSS like `-var(--sp-2)`, which
// browsers silently discard; negated custom properties must use
// `calc(-1 * var(--...))`.
func TestNoNegativeVarSyntax(t *testing.T) {
	negVar := regexp.MustCompile(`-var\(`)
	files := 0
	err := fs.WalkDir(Static, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, err := fs.ReadFile(Static, path)
		if err != nil {
			return err
		}
		files++
		for i, line := range strings.Split(string(b), "\n") {
			if negVar.MatchString(line) {
				t.Errorf("%s:%d: invalid -var(...) syntax (use calc(-1 * var(...))): %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("no stylesheets were read, so the check proved nothing")
	}
}

// TestEveryVarReferencesADefinedToken prevents undefined custom properties
// (such as --rule in .explore-next) from silently falling back to light-only
// colours in dark mode.
func TestEveryVarReferencesADefinedToken(t *testing.T) {
	defRe := regexp.MustCompile(`(--[a-z0-9-]+)\s*:`)
	useRe := regexp.MustCompile(`var\((--[a-z0-9-]+)`)
	defined := map[string]bool{}
	cssFiles := map[string]string{}

	err := fs.WalkDir(Static, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, err := fs.ReadFile(Static, path)
		if err != nil {
			return err
		}
		body := string(b)
		cssFiles[path] = body
		for _, m := range defRe.FindAllStringSubmatch(body, -1) {
			defined[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cssFiles) == 0 {
		t.Fatal("no stylesheets were read")
	}
	for path, body := range cssFiles {
		for i, line := range strings.Split(body, "\n") {
			for _, m := range useRe.FindAllStringSubmatch(line, -1) {
				if !defined[m[1]] {
					t.Errorf("%s:%d: undefined CSS custom property %s", path, i+1, m[1])
				}
			}
		}
	}
}

// TestAccessibleCSSRules guards WCAG 2.1 AA contrast, VoiceOver table
// semantics, and dropdown viewport anchoring in CSS.
func TestAccessibleCSSRules(t *testing.T) {
	styleBytes, err := fs.ReadFile(Static, "static/css/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	style := string(styleBytes)

	// Hairline token --line has ~1.3:1 contrast and must never be used as text colour.
	if regexp.MustCompile(`\.party-absent\s*\{[^}]*color:\s*var\(--line\)`).MatchString(style) {
		t.Error("style.css: .party-absent uses var(--line) as text colour (fails WCAG 2.1 AA contrast)")
	}
	if regexp.MustCompile(`\.party-budget\s+td\.missing\s*\{[^}]*color:\s*var\(--line\)`).MatchString(style) {
		t.Error("style.css: .party-budget td.missing uses var(--line) as text colour (fails WCAG 2.1 AA contrast)")
	}

	// .nav-explore-list must anchor to header .wrap (right: 0), never center on
	// the right-aligned trigger with left: 50% + translateX(-50%) (overflows at 521-1050px).
	exploreListRe := regexp.MustCompile(`(?s)\.nav-explore-list\s*\{([^}]*)\}`)
	if m := exploreListRe.FindStringSubmatch(style); m == nil {
		t.Fatal("style.css: .nav-explore-list rule not found")
	} else {
		if strings.Contains(m[1], "translateX(-50%)") {
			t.Error("style.css: .nav-explore-list centers with translateX(-50%), overflowing the right viewport edge at 521-1050px")
		}
		if !strings.Contains(m[1], "right: 0") {
			t.Error("style.css: .nav-explore-list must anchor to right: 0 inside header.site .wrap")
		}
	}

	// .data-table must not use display: block, which strips table semantics in VoiceOver.
	vizBytes, err := fs.ReadFile(Static, "static/css/viz.css")
	if err != nil {
		t.Fatalf("read viz.css: %v", err)
	}
	if regexp.MustCompile(`(?s)\.data-table\s*\{[^}]*display:\s*block`).MatchString(string(vizBytes)) {
		t.Error("viz.css: .data-table uses display: block, breaking screen-reader table semantics")
	}
}

// TestPR23MobileLayoutDropdownChevronAndTouchTargets guards against mobile
// overflow on /utsagn/1, missing dropdown chevron on Utforsk, full-width
// closed .nav-explore bloating mobile header height, and undersized touch
// targets on interactive controls.
func TestPR23MobileLayoutDropdownChevronAndTouchTargets(t *testing.T) {
	stmtBytes, err := fs.ReadFile(Static, "static/css/statement.css")
	if err != nil {
		t.Fatalf("read statement.css: %v", err)
	}
	stmtCSS := string(stmtBytes)
	if !regexp.MustCompile(`(?s)\.pc-split\s*\{[^}]*min-width:\s*0`).MatchString(stmtCSS) {
		t.Error("statement.css: .pc-split missing min-width: 0 to prevent horizontal overflow")
	}
	if !regexp.MustCompile(`(?s)\.pc-split\s+\.sc-pos\s*\{[^}]*white-space:\s*normal`).MatchString(stmtCSS) {
		t.Error("statement.css: .pc-split .sc-pos must set white-space: normal so adjacent tags wrap at 375px")
	}

	styleBytes, err := fs.ReadFile(Static, "static/css/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	styleCSS := string(styleBytes)
	if !regexp.MustCompile(`(?s)\.nav-explore\s*>\s*summary::after\s*\{[^}]*content:`).MatchString(styleCSS) {
		t.Error("style.css: .nav-explore > summary::after missing dropdown chevron indicator")
	}
	if regexp.MustCompile(`(?s)\.nav-explore\s*\{\s*width:\s*100%;\s*\}`).MatchString(styleCSS) {
		t.Error("style.css: closed .nav-explore must not force width: 100% on mobile (bloats header to 4 rows)")
	}
	for _, sel := range []string{`\.weight-btn`, `\.quiz-to-result`, `\.quiz-track-btn`, `\.program-nav-link`} {
		re := regexp.MustCompile(`(?s)` + sel + `\s*\{[^}]*min-height:\s*(40|44)px`)
		if !re.MatchString(styleCSS) {
			t.Errorf("style.css: %s must define min-height: 40px or 44px for touch targets", sel)
		}
	}
}
