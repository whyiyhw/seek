package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePage(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// The regression this guard exists for: href copied from the .md filename
// (guide-goal.html) while the HTML page is goal.html.
func TestCheckLinks_CatchesGuidePrefixTypo(t *testing.T) {
	dir := t.TempDir()
	writePage(t, dir, "goal.html", `<h1>Goal</h1>`)
	page := writePage(t, dir, "autopilot.html", `<a href="guide-goal.html">Goal</a>`)

	broken := checkLinks([]string{page})
	if len(broken) != 1 || broken[0].Href != "guide-goal.html" {
		t.Fatalf("want exactly guide-goal.html flagged, got %+v", broken)
	}
}

func TestCheckLinks_ResolvesRelativeToPageDir(t *testing.T) {
	dir := t.TempDir()
	writePage(t, dir, "index.html", `<h1>Home</h1>`)
	writePage(t, dir, "docs/goal.html", `<h1>Goal</h1>`)
	writePage(t, dir, "docs/cron.html", `<h1>Cron</h1>`)

	landing := writePage(t, dir, "landing.html", `<a href="docs/goal.html">Docs</a>`)
	docs := writePage(t, dir, "docs/autopilot.html", strings.Join([]string{
		`<a href="goal.html">ok</a>`,
		`<a href="goal.html#see-also">fragment ok</a>`,
		`<a href="goal.html?x=1">query ok</a>`,
		`<a href="../index.html">up ok</a>`,
		`<a href='cron.html'>single quotes ok</a>`,
		`<a href="missing.html">broken</a>`,
		`<a href="../nowhere.html#x">broken with fragment</a>`,
	}, "\n"))

	broken := checkLinks([]string{landing, docs})
	if len(broken) != 2 {
		t.Fatalf("want 2 broken links, got %+v", broken)
	}
	if broken[0].Href != "missing.html" || broken[1].Href != "../nowhere.html#x" {
		t.Fatalf("unexpected broken set: %+v", broken)
	}
}

// Non-file hrefs must never be treated as local paths — the docs pages carry
// all of these (CDN stylesheets, skip links, favicons, mailto, data URIs).
func TestCheckLinks_SkipsNonLocalHrefs(t *testing.T) {
	dir := t.TempDir()
	page := writePage(t, dir, "page.html", strings.Join([]string{
		`<a href="https://example.com/x.html">https</a>`,
		`<a href="http://example.com/x.html">http</a>`,
		`<a href="//cdn.example.com/x.js">protocol-relative</a>`,
		`<a href="mailto:someone@example.com">mailto</a>`,
		`<a href="data:image/png;base64,AAAA">data</a>`,
		`<a href="#main">fragment</a>`,
		`<a href="#top">fragment</a>`,
		`<a href="/favicon.ico">root-relative</a>`,
		`<a href="/docs/">root-relative dir</a>`,
		`<a href="">empty</a>`,
	}, "\n"))

	if broken := checkLinks([]string{page}); len(broken) != 0 {
		t.Fatalf("non-local hrefs must be skipped, got %+v", broken)
	}
}

// repoRoot switches cwd to the repository root (tests run in scripts/gendocssearch).
func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(wd, "..", "..")
	if _, err := os.Stat(filepath.Join(root, "examples", "docs")); err != nil {
		t.Skip("repo root not found from test cwd")
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
	return root
}

// Scanning the docs dir also validates the landing pages one level up
// (examples/*.html link into docs/); any other dir scans only its own pages.
func TestLinkPages_IncludesLandingWhenScanningDocs(t *testing.T) {
	repoRoot(t)
	docs := filepath.Join("examples", "docs", "index.html")
	if got := linkPages("examples/docs", []string{docs}); len(got) < 2 {
		t.Fatalf("want docs pages + examples/*.html landing pages, got %v", got)
	}
	tmp := t.TempDir()
	p := writePage(t, tmp, "index.html", `<a href="index.html">self</a>`)
	if got := linkPages(tmp, []string{p}); len(got) != 1 {
		t.Fatalf("explicit temp dir must scan only its own pages, got %v", got)
	}
}

func TestCheckLinks_RealDocsTreeIsClean(t *testing.T) {
	repoRoot(t)
	matches, err := filepath.Glob(filepath.Join("examples/docs", "*.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("no docs pages found")
	}
	if broken := checkLinks(linkPages("examples/docs", matches)); len(broken) != 0 {
		t.Fatalf("docs site has broken relative links: %+v", broken)
	}
}
