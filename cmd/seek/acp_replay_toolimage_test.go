package main

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// read-vision's image message never becomes a user bubble on ACP load.
func TestACPReplay_SkipsToolImageMessage(t *testing.T) {
	ups := acpReplayUpdates("s", []deepseek.Message{{Role: deepseek.RoleUser, Content: "look"}, deepseek.Message{Role: deepseek.RoleUser, Content: "[image: /p/shot.png — from read c1, attached natively · 4x3 · 9 bytes]", Images: []deepseek.ImagePart{{Asset: "a.png"}}}}, "/p", nil)
	n := 0
	for _, u := range ups {
		if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "user_message_chunk" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("user chunks = %d: %+v", n, ups)
	}
}
