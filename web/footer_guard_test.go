package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// TestEveryFooterLinksTheDataPage. The dataset is only useful to a reader who
// can find it, and the footer is where a reader looks for licence, source and
// downloads. Every HTML page template must carry a semantic <footer class="site">
// landmark (either directly or via {{template "sitefooter"}}), include
// {{template "footerlinks"}}, and link /data.
//
// /data itself is exempt from linking to itself in prose, but must still have
// a <footer class="site"> landmark with {{template "footerlinks"}}.
func TestEveryFooterLinksTheDataPage(t *testing.T) {
	footer := regexp.MustCompile(`(?s)<footer\b[^>]*>.*?</footer>`)
	siteFooterDef := regexp.MustCompile(`(?s)\{\{define "sitefooter"\}\}(.*?)\{\{end\}\}`)

	partialsBytes, err := fs.ReadFile(Templates, "templates/partials.tmpl")
	if err != nil {
		t.Fatalf("read partials.tmpl: %v", err)
	}
	var sharedFooter string
	if m := siteFooterDef.FindSubmatch(partialsBytes); m != nil {
		sharedFooter = string(m[1])
	}

	checked := 0
	err = fs.WalkDir(Templates, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html.tmpl") {
			return err
		}
		b, err := fs.ReadFile(Templates, path)
		if err != nil {
			return err
		}
		body := string(b)
		checked++

		var frag string
		if strings.Contains(body, `{{template "sitefooter"}}`) {
			if sharedFooter == "" {
				t.Errorf("%s: uses {{template \"sitefooter\"}}, but partials.tmpl does not define sitefooter", path)
				return nil
			}
			frag = sharedFooter
		} else {
			m := footer.FindString(body)
			if m == "" {
				t.Errorf("%s: missing <footer> landmark", path)
				return nil
			}
			frag = m
		}

		if !strings.Contains(frag, `<footer class="site">`) {
			t.Errorf("%s: footer must use <footer class=\"site\">, got: %.40s", path, frag)
		}
		if !strings.Contains(frag, `{{template "footerlinks"}}`) {
			t.Errorf("%s: footer does not include {{template \"footerlinks\"}}", path)
		}
		if path != "templates/data.html.tmpl" && !strings.Contains(frag, `href="/data"`) {
			t.Errorf("%s: footer does not link /data", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Fatalf("checked only %d page templates, want at least 20", checked)
	}
	t.Logf("checked %d page templates, all with unified <footer class=\"site\">", checked)
}

// TestEveryHTMLTemplateHasExactlyOneH1 ensures no page template ships without
// an <h1> (as statement.html.tmpl and program.html.tmpl previously did) or
// with duplicate <h1> elements.
func TestEveryHTMLTemplateHasExactlyOneH1(t *testing.T) {
	checked := 0
	err := fs.WalkDir(Templates, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html.tmpl") {
			return err
		}
		b, err := fs.ReadFile(Templates, path)
		if err != nil {
			return err
		}
		checked++
		n := strings.Count(string(b), "<h1")
		if n != 1 {
			t.Errorf("%s: has %d <h1> elements, want exactly 1", path, n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Fatalf("checked only %d page templates, want at least 20", checked)
	}
}

// TestEveryDataTableIsInsideTableScroll ensures every .data-table sits inside a
// .table-scroll wrapper so tables scroll horizontally on narrow viewports
// without resorting to display: block (which breaks screen-reader table semantics).
func TestEveryDataTableIsInsideTableScroll(t *testing.T) {
	tableRe := regexp.MustCompile(`<table\b[^>]*class="[^"]*\bdata-table\b`)
	checked := 0
	err := fs.WalkDir(Templates, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html.tmpl") {
			return err
		}
		b, err := fs.ReadFile(Templates, path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			if !tableRe.MatchString(line) {
				continue
			}
			checked++
			prev := ""
			if i > 0 {
				prev = lines[i-1]
			}
			if !strings.Contains(prev, `class="table-scroll"`) {
				t.Errorf("%s:%d: <table class=\"data-table\"> is not immediately wrapped in <div class=\"table-scroll\">", path, i+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("found no data-table elements; guard proved nothing")
	}
}
