package sessionexport

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestRender_ToolImageMessageIsNotTheUser(t *testing.T) {
	out := Render(&session.Session{ID: "s", Messages: []deepseek.Message{{Role: deepseek.RoleUser, Content: "look"}, deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 9 bytes]", Images: []deepseek.ImagePart{{Asset: "a.png"}}}}})
	if strings.Count(out, "## User") != 1 || !strings.Contains(out, "## Tool image") || !strings.Contains(out, "*[image: a.png]*") {
		t.Fatalf("export:\n%s", out)
	}
}
