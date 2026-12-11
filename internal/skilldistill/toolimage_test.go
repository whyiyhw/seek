package skilldistill

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestSkillDistill_SkipsToolImageMessage(t *testing.T) {
	hist := []deepseek.Message{{Role: deepseek.RoleUser, Content: "hi"}, deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 9 bytes]", Images: []deepseek.ImagePart{{Asset: "a.png"}}}}
	if g := MechanicalGate(hist); !strings.HasPrefix(g.Detail, "1 messages") {
		t.Fatalf("gate counted the image message: %+v", g)
	}
	if got := RenderTranscript(hist); strings.Contains(got, "shot.png") {
		t.Fatalf("transcript: %q", got)
	}
}
