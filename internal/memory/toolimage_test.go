package memory

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestDistillAndDream_SkipToolImageMessage(t *testing.T) {
	hist := []deepseek.Message{{Role: deepseek.RoleUser, Content: "hi"}, deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 9 bytes]", Images: []deepseek.ImagePart{{Asset: "a.png"}}}}
	if got := BuildDistillUserMessage(hist, 3); strings.Contains(got, "shot.png") {
		t.Fatalf("distill: %q", got)
	}
	if got := BuildDreamUserMessage(DreamInput{Sessions: []DreamSession{{ID: "s", Messages: hist}}}); strings.Contains(got, "shot.png") {
		t.Fatalf("dream: %q", got)
	}
}
