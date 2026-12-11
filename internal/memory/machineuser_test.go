package memory

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// The c_eegyfs worst case: a guidance hint (or any other machine-written
// user turn) must never reach distill/dream as "user: …", while a human
// who typed "continue" still does.
func TestDistillAndDream_SkipMachineUserMessages(t *testing.T) {
	hist := []deepseek.Message{
		{Role: deepseek.RoleUser, Content: "continue"},
		{Role: deepseek.RoleUser, Content: "You have issued this exact call 3 times and it failed each time: `bash` GUIDANCE"},
		{Role: deepseek.RoleUser, Content: "[auto-continue] Continue from where you left off.\n\n[Mode: yolo — write, edit, and bash are unrestricted.]"},
		{Role: deepseek.RoleUser, Content: "<context source=\"memory.soul\">\nSOUL\n</context>"},
	}
	for name, got := range map[string]string{
		"distill": BuildDistillUserMessage(hist, 3),
		"dream":   BuildDreamUserMessage(DreamInput{Sessions: []DreamSession{{ID: "s", Messages: hist}}}),
	} {
		for _, leak := range []string{"GUIDANCE", "auto-continue", "SOUL"} {
			if strings.Contains(got, leak) {
				t.Errorf("%s: machine message %q leaked:\n%s", name, leak, got)
			}
		}
		if !strings.Contains(got, "user: continue") {
			t.Errorf("%s: the human's \"continue\" was dropped:\n%s", name, got)
		}
	}
}
