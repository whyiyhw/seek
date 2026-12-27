// Package imgrefs detects image-file references in user input. The stat gate
// is load-bearing: a bare ".png" inside a snippet, URL or error message must
// not attach an image.
package imgrefs

import (
	"os"
	"path/filepath"
	"strings"
)

var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".webp": true,
	".tiff": true, ".bmp": true, ".heic": true, ".gif": true,
}

// Detect returns, in order and de-duplicated, the tokens in text that
// reference an existing regular file with an image extension. A
// leading "@" is stripped so "@shot.png" works.
func Detect(text string) []string {
	seen := map[string]bool{}
	var out []string
	for tok := range strings.FieldsSeq(text) {
		p := cleanToken(tok)
		if p == "" || seen[p] {
			continue
		}
		if !imageExts[strings.ToLower(filepath.Ext(p))] {
			continue
		}
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			continue // not a real file → not an image reference
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func cleanToken(tok string) string {
	for {
		prev := tok
		tok = strings.Trim(tok, "\"'`()[]<>")
		tok = strings.TrimRight(tok, ".,;:!?")
		tok = strings.TrimPrefix(tok, "@")
		if tok == prev {
			return tok
		}
	}
}
