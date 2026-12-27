package suggester

import (
	"strings"
	"unicode"
)

const matchPrefixRunes = 3

// The match is deliberately generous: a false match is cheaper than injecting
// a confusing calibration when the user did what was predicted.
func normalizedMatch(actual, predicted string) bool {
	a := normalize(actual)
	p := normalize(predicted)
	if a == "" || p == "" {
		return false
	}
	if a == p {
		return true
	}
	if pPrefix := runePrefix(p, matchPrefixRunes); pPrefix != "" && strings.Contains(a, pPrefix) {
		return true
	}
	if aPrefix := runePrefix(a, matchPrefixRunes); aPrefix != "" && strings.Contains(p, aPrefix) {
		return true
	}
	return false
}

// runePrefix returns the first n runes of s as a string. UTF-8-safe;
// byte-based s[:n] would slice mid-codepoint on CJK input.
func runePrefix(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// normalize drops CJK punctuation too, otherwise "好的。" slips past the noise
// denylist.
func normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true // suppress leading space
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case unicode.IsSpace(r):
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
		case unicode.IsPunct(r):
			// Drop punctuation in both ASCII and CJK ranges.
			continue
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimRight(b.String(), " ")
}
