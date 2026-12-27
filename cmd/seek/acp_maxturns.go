package main

// The visible notice exists because Paseo shows stopReason max_turn_requests
// as a completed turn. The bound comes from SEEK_ACP_MAX_TURNS, since
// flag.Parse never reaches the acp lane.

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
)

// acpMaxTurnsEnvVar overrides the agent-loop turn bound on the ACP lane.
const acpMaxTurnsEnvVar = "SEEK_ACP_MAX_TURNS"

// ok=false when unset. A bad value is warned about and ignored: a typo in a
// host's env block must not stop a headless spawn.
func acpMaxTurnsFromEnv(getenv func(string) string) (int, bool) {
	raw := strings.TrimSpace(getenv(acpMaxTurnsEnvVar))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		fmt.Fprintf(os.Stderr, "acp: ignoring %s=%q — want a positive integer\n", acpMaxTurnsEnvVar, raw)
		return 0, false
	}
	return n, true
}

// maxTurnsNotice rides the plain agent_message_chunk shape with a messageId of its own
// (never shared with the answer text or with a previous notice's) so the
// client shows it as its own message instead of gluing it onto the last
// assistant bubble.
func (b *acpBackend) maxTurnsNotice(sessionID string, turns, limit int, sendU func(acp.SessionUpdate)) {
	b.mu.Lock()
	b.noticeSeq++
	n := b.noticeSeq
	b.mu.Unlock()
	text := fmt.Sprintf("⚠ Turn limit reached — this turn stopped after %d model turns (max_turns=%d) without a final answer. The conversation is saved; your next message continues from where it left off, or raise SEEK_ACP_MAX_TURNS / --max-turns.",
		turns, limit)
	sendU(acp.SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"messageId":     fmt.Sprintf("%s:max_turns-%d", sessionID, n),
		"content":       map[string]any{"type": "text", "text": text},
	}})
}

// maxTurnsDetail is the termination frame's human-readable detail for a
// FinishMaxTurns stop.
func maxTurnsDetail(turns, limit int) string {
	return fmt.Sprintf("turn limit reached: %d model turn(s) ran without the model settling on a final answer (max_turns=%d) — raise --max-turns or SEEK_ACP_MAX_TURNS to continue", turns, limit)
}
