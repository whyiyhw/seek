package main

// acp_maxturns.go — the ACP lane's turn bound and its visible stop notice.
//
// `seek acp` runs with the same Config.MaxTurns the CLI flag --max-turns
// feeds (default 200), but flag.Parse never reaches this lane ("acp" is a
// positional), so the host's env block is the only knob — SEEK_ACP_MAX_TURNS,
// same precedent as SEEK_ACP_EFFORT / SEEK_ACP_CONTEXT.
//
// Why the notice matters: when the loop exhausts MaxTurns the round is a
// PLANNED stop (no ErrorEvent) whose typed finish is pkg/agent
// FinishMaxTurns. The termination frame carries it (stopReason=max_turns,
// response stopReason=max_turn_requests per the ACP spec), but the Paseo
// build in use maps every non-cancelled stopReason — max_turn_requests
// included — to "turn_completed", and it does not know the
// _seek_turn_stop extension either: the user sees a finished-looking turn
// that just stopped. So, exactly like the compaction notice
// (acp_compact.go), the lane also emits one visible agent_message_chunk
// with its own messageId, which Paseo renders as a separate assistant
// message: the human reads why it stopped and that "continue" resumes.

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
)

// acpMaxTurnsEnvVar overrides the agent-loop turn bound on the ACP lane.
const acpMaxTurnsEnvVar = "SEEK_ACP_MAX_TURNS"

// acpMaxTurnsFromEnv reads SEEK_ACP_MAX_TURNS (a positive integer). ok=false
// when unset/blank; an unparseable or non-positive value is reported on
// stderr and ignored (the lane keeps its built-in default) — same posture
// as acpEffortFromEnv / acpContextFromEnv: a typo in a host's env block
// must not stop a headless spawn.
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

// maxTurnsNotice emits the visible notice for a round cut by MaxTurns.
// It rides the plain agent_message_chunk shape with a messageId of its own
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
