package tools

import (
	"bytes"
	"fmt"
)

// ClampMiddle bounds out to maxBytes while keeping BOTH ends — the first
// headBytes and the tail filling the rest of the budget after the marker
// — and reports how many bytes were dropped. markerFmt is the elision
// notice spliced between the two kept spans; it takes exactly one int
// argument: the elided size in KiB (rounded up). Cuts land on line
// boundaries when the window holds a newline; a single enormous line is
// cut mid-line so the budget still holds.
//
// Both-end retention is the whole point: tools that run a command (bash)
// or proxy a remote payload (MCP) put the verdict / the fresh tail
// LAST, so head-only truncation feeds the model the preamble and hides
// the outcome — a silent wrong answer rather than a degraded one. It
// lives here so bash's clampOutput and mcptool's Bridge.Execute share
// one implementation instead of drifting copies.
func ClampMiddle(out []byte, maxBytes, headBytes int, markerFmt string) (clamped []byte, elidedBytes int) {
	if len(out) <= maxBytes {
		return out, 0
	}

	// Reserve room for the marker itself so the result stays within
	// budget even after splicing (worst-case KiB count is 6 digits for
	// any output a tool can realistically produce; pad generously).
	markerBudget := len(fmt.Sprintf(markerFmt, 999999))

	if headBytes < 0 {
		headBytes = 0
	}
	head := headBytes
	tail := maxBytes - head - markerBudget
	if tail < 0 {
		// Degenerate config (marker larger than the budget, or headBytes
		// alone over budget). Fall back to tail-only — the outcome matters
		// more than the preamble — still leaving room for the marker.
		head, tail = 0, max(0, maxBytes-markerBudget)
	}
	if head > len(out) {
		head = len(out)
	}

	// Extend the head back to the last newline inside its window so the
	// kept prefix ends on a complete line.
	if head > 0 {
		if nl := bytes.LastIndexByte(out[:head], '\n'); nl >= 0 {
			head = nl + 1
		}
	}
	// Pull the tail start forward to just after the first newline in its
	// window so the kept suffix begins on a complete line.
	tailStart := max(len(out)-tail, head)
	if nl := bytes.IndexByte(out[tailStart:], '\n'); nl >= 0 && tailStart+nl+1 < len(out) {
		tailStart += nl + 1
	}

	elided := tailStart - head
	if elided <= 0 {
		// Line-boundary adjustment consumed the gap; nothing to elide.
		return out, 0
	}

	var b bytes.Buffer
	b.Grow(head + markerBudget + (len(out) - tailStart))
	b.Write(out[:head])
	fmt.Fprintf(&b, markerFmt, (elided+1023)/1024)
	b.Write(out[tailStart:])
	return b.Bytes(), elided
}
