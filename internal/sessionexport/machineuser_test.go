package sessionexport

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Machine-written user turns are kept but labelled; a human "continue"
// stays under "## User".
func TestRender_MachineUserMessagesRelabelled(t *testing.T) {
	out := Render(&session.Session{ID: "s", Messages: []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off."},
		{Role: deepseek.RoleUser, Content: "You have issued this exact call 3 times and it failed each time: `x`"},
	}})
	if n := strings.Count(out, "## User"); n != 1 {
		t.Fatalf("## User sections = %d, want 1:\n%s", n, out)
	}
	for _, want := range []string{"## seek · auto-continue", "## seek · guidance", "Continue from where you left off."} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
}
