package controlplane

import (
	"strings"
	"testing"
)

func TestWeb_StatusLineStaysReadableByScreenReaders(t *testing.T) {
	page := string(webPage)
	if !strings.Contains(page, `<header id="status" class="warn" aria-live="polite">`) {
		t.Error("the connection status is no longer a live region")
	}
	hidden := false
	for _, r := range styleRules(webPage) {
		if r.media == "" && r.sel == "#status" {
			hidden = hidden || cssDecl(r.body, "clip-path") == "inset(50%)"
			if cssDecl(r.body, "display") == "none" {
				t.Error("display: none hides the status from screen readers too")
			}
		}
	}
	if !hidden {
		t.Error("the status is no longer visually hidden with clip-path: inset(50%)")
	}
}

func TestWeb_IconLicenceIsCredited(t *testing.T) {
	for _, want := range []string{"Lucide", "ISC License"} {
		if !strings.Contains(string(webPage), want) {
			t.Errorf("the page no longer credits the vendored icons: %q is missing", want)
		}
	}
}

func TestWeb_TrendLineContrast(t *testing.T) {
	page := string(webPage)
	for theme, anchor := range map[string]string{"dark": "  :root {", "light": `  :root[data-theme="light"] {`} {
		block, err := cssBlockAt(page, anchor)
		if err != nil {
			t.Fatalf("%s: %v", theme, err)
		}
		line, _ := cssToken(block, "--seek-ok")
		card, _ := cssToken(block, "--seek-panel")
		if !strings.HasPrefix(line, "#") || !strings.HasPrefix(card, "#") {
			t.Fatalf("%s: --seek-ok = %q, --seek-panel = %q, want hex colours", theme, line, card)
		}
		if got := wcagContrast(line, card); got < 3 {
			t.Errorf("%s: the cache line on the card = %.2f:1, want at least 3:1", theme, got)
		}
	}
}
