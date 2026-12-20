package tools

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// clamp_test.go pins ClampMiddle — the shared head+tail elision used by
// bash's clampOutput and mcptool's clampResult. Both-end retention is the
// contract: commands put the verdict LAST and MCP listings put fresh detail
// at either end, so a head-only cut would hide the outcome.

const testClampMarker = "\n... [%d KiB elided] ...\n"

func TestClampMiddle_UnderBudgetIsUntouched(t *testing.T) {
	in := []byte("short output\nsecond line\n")
	got, elided := ClampMiddle(in, 1024, 128, testClampMarker)
	if elided != 0 {
		t.Errorf("elided = %d, want 0", elided)
	}
	if !bytes.Equal(got, in) {
		t.Errorf("under-budget output mutated: %q", got)
	}
}

func TestClampMiddle_ExactlyBudgetIsUntouched(t *testing.T) {
	in := []byte(strings.Repeat("x", 100))
	got, elided := ClampMiddle(in, len(in), 10, testClampMarker)
	if elided != 0 || !bytes.Equal(got, in) {
		t.Errorf("exactly-budget input: elided=%d changed=%v", elided, !bytes.Equal(got, in))
	}
}

func TestClampMiddle_EmptyInput(t *testing.T) {
	got, elided := ClampMiddle(nil, 100, 10, testClampMarker)
	if elided != 0 || len(got) != 0 {
		t.Errorf("nil input: got %q elided %d", got, elided)
	}
}

func TestClampMiddle_KeepsBothEndsWithinBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString("HEAD_SENTINEL\n")
	for b.Len() < 64*1024 {
		b.WriteString("filler line that is not interesting at all\n")
	}
	b.WriteString("TAIL_SENTINEL\n")
	in := []byte(b.String())

	const maxBytes, headBytes = 8192, 1024
	got, elided := ClampMiddle(in, maxBytes, headBytes, testClampMarker)
	if elided <= 0 {
		t.Fatalf("elided = %d, want > 0", elided)
	}
	s := string(got)
	if !strings.HasPrefix(s, "HEAD_SENTINEL\n") {
		t.Error("head sentinel missing — head must be kept from byte 0")
	}
	if !strings.HasSuffix(s, "TAIL_SENTINEL\n") {
		t.Error("tail sentinel missing — tail must be kept through the last byte")
	}
	if !strings.Contains(s, "KiB elided]") {
		t.Errorf("marker missing: %q", s[len(s)-120:])
	}
	if len(got) > maxBytes {
		t.Errorf("clamped to %d bytes, want <= %d", len(got), maxBytes)
	}
	// The reported count is what was dropped: input = kept head+tail + elided.
	kept := len(got) - len(fmt.Sprintf(testClampMarker, (elided+1023)/1024))
	if kept+elided != len(in) {
		t.Errorf("kept(%d) + elided(%d) = %d, want input len %d", kept, elided, kept+elided, len(in))
	}
}

func TestClampMiddle_CutsOnLineBoundaries(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < 40*1024; i++ {
		fmt.Fprintf(&b, "line-%06d-%s\n", i, strings.Repeat("a", 30))
	}
	got, _ := ClampMiddle([]byte(b.String()), 8192, 1024, testClampMarker)
	s := string(got)
	markerAt := strings.Index(s, "\n... [")
	if markerAt <= 0 {
		t.Fatalf("marker not found: %q", s)
	}
	head := s[:markerAt]
	if !strings.HasPrefix(head, "line-000000-") {
		t.Errorf("head does not start at byte 0: %q", head[:20])
	}
	if !strings.HasSuffix(head, "\n") {
		t.Errorf("head cut mid-line: %q", head[max(0, len(head)-20):])
	}
	after := s[strings.Index(s, "KiB elided] ...\n")+len("KiB elided] ...\n"):]
	if !strings.HasSuffix(after, "\n") {
		t.Errorf("tail does not end with a newline: %q", after[max(0, len(after)-20):])
	}
	if !strings.HasPrefix(after, "line-") {
		t.Errorf("tail starts mid-line: %q", after[:min(40, len(after))])
	}
}

// A single enormous line (no newline anywhere) is cut mid-line so the
// budget still holds.
func TestClampMiddle_NoNewlinesStillBounded(t *testing.T) {
	in := []byte("START" + strings.Repeat("x", 50_000) + "END")
	got, elided := ClampMiddle(in, 4096, 512, testClampMarker)
	if elided <= 0 {
		t.Fatalf("elided = %d, want > 0", elided)
	}
	if len(got) > 4096 {
		t.Errorf("len = %d, want <= 4096", len(got))
	}
	if !bytes.HasPrefix(got, []byte("START")) || !bytes.HasSuffix(got, []byte("END")) {
		t.Errorf("both ends must survive: %q ... %q", got[:16], got[len(got)-16:])
	}
	if !bytes.Contains(got, []byte("KiB elided]")) {
		t.Error("elision marker missing")
	}
}

// Degenerate headBytes: negative means 0 (tail-only), and an oversized head
// must not underflow the tail budget or overrun the budget.
func TestClampMiddle_DegenerateHeadBytes(t *testing.T) {
	in := []byte(strings.Repeat("a\n", 5000))
	got, elided := ClampMiddle(in, 4096, -100, testClampMarker)
	if elided <= 0 {
		t.Fatalf("negative head: elided = %d, want > 0", elided)
	}
	if len(got) > 4096 {
		t.Errorf("negative head: len = %d, want <= 4096", len(got))
	}
	if !bytes.HasSuffix(got, []byte("a\n")) {
		t.Errorf("negative head: tail not kept: %q", got[max(0, len(got)-10):])
	}

	// Oversized head: the whole budget is "head" — nothing left for the tail
	// or the marker — so the head is truncated to fit the budget.
	big, elided := ClampMiddle(in, 4096, 1<<20, testClampMarker)
	if elided <= 0 {
		t.Fatalf("oversized head: elided = %d, want > 0", elided)
	}
	if len(big) > 4096 {
		t.Errorf("oversized head: len = %d, want <= 4096", len(big))
	}
}

// A marker so large it exceeds the budget falls back gracefully (never a
// negative slice, never a panic).
func TestClampMiddle_OversizedMarkerDoesNotPanic(t *testing.T) {
	in := []byte(strings.Repeat("line\n", 2000))
	huge := strings.Repeat("M", 5000) + "%d"
	got, _ := ClampMiddle(in, 1024, 256, huge)
	if len(got) == 0 {
		t.Fatal("oversized marker: empty result")
	}
}

// The KiB figure in the marker is ceil(elided/1024).
func TestClampMiddle_MarkerPreservesElidedKiB(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 3000; i++ {
		b.WriteString("0123456789012345678901234567890123456789\n")
	}
	in := []byte(b.String())
	got, elided := ClampMiddle(in, 4096, 512, testClampMarker)
	if elided <= 0 {
		t.Fatalf("elided = %d", elided)
	}
	wantKiB := (elided + 1023) / 1024
	if !strings.Contains(string(got), fmt.Sprintf("[%d KiB elided]", wantKiB)) {
		t.Errorf("marker KiB does not match elided=%d (want %d): %q", elided, wantKiB, got[len(got)-40:])
	}
}
