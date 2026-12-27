package suggester

import (
	"regexp"
	"strings"
)

const tailScanRunes = 300

var questionRe = regexp.MustCompile(`[?？]`)

var multiChoiceRe = regexp.MustCompile(`\[[A-Da-d]\]|\b[A-D]\)|\bOption\s+[A-D]\b|选项\s*[ABCD]`)

var intentPhrases = []string{
	"shall i",
	"should i",
	"would you",
	"do you want",
	"want me to",
	"let me know",
	"which would",
	"please confirm",
	"请告诉我",
	"需要我",
	"要不要",
	"你想",
	"希望我",
	"你需要",
}

// ShouldPredict reports whether the turn that just ended invites a reply; a
// cheap heuristic that gates the side-channel prediction call.
func ShouldPredict(lastAssistantContent string) bool {
	if lastAssistantContent == "" {
		return false
	}
	tail := tailRunes(lastAssistantContent, tailScanRunes)
	if questionRe.MatchString(tail) {
		return true
	}
	if multiChoiceRe.MatchString(tail) {
		return true
	}
	lower := strings.ToLower(tail)
	for _, p := range intentPhrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// tailRunes returns the last n runes of s. UTF-8-safe — byte-based
// s[len(s)-n:] would slice mid-codepoint on CJK input.
func tailRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}
