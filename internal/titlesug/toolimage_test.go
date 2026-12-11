package titlesug

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestOpeningTranscript_SkipsToolImageMessage(t *testing.T) {
	got := openingTranscript([]deepseek.Message{{Role: deepseek.RoleUser, Content: "fix the chart"}, deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 9 bytes]", Images: []deepseek.ImagePart{{Asset: "a.png"}}}})
	if strings.Contains(got, "shot.png") {
		t.Fatalf("image marker leaked into the title input: %q", got)
	}
}
