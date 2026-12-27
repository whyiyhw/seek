package agent

// Images a tool reads are appended as ONE user message after the batch's tool
// results: DeepSeek silently ignores images in tool messages, and appending
// keeps the prefix cache (docs/prd/feature-read-vision.md).

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// ToolImageStore persists tool-read images as content-addressed assets and
// sizes stored assets for the session budget.
type ToolImageStore interface {
	Put(ext string, data []byte) (asset string, err error)
	Size(asset string) (int64, error)
}

// Write-time limits (PRD §7, decided 2026-12-11 §11 Q3). The per-image
// fit (long edge, byte cap) is internal/imgfit's; these are the counts.
const (
	maxBatchImages       = 4
	maxSessionImages     = 20
	maxSessionImageBytes = 32 << 20
)

// Reasons the agent itself gives (the tool gives fit failures).
const (
	reasonNoVision = "the current model cannot view images"
	reasonNoStore  = "this session has no image store"
	reasonBudget   = "session image budget exhausted — /compact or start a new session"
)

// imageBatch collects one tool batch's offers, indexed by call. Read-only
// calls run concurrently, so Put is locked; the ORDER of adjudication
// comes from the call index, never from arrival.
type imageBatch struct {
	mu    sync.Mutex
	cands [][]tools.ImageCandidate
	// Batch-wide refusal decided before dispatch so a refused read skips
	// decoding; the budget fold stays exact because nothing appends to history
	// during the batch.
	decline string
	count   int
	bytes   int64
}

func (a *Agent) newImageBatch(n int) *imageBatch {
	b := &imageBatch{cands: make([][]tools.ImageCandidate, n)}
	switch {
	case !a.cfg.ToolImages:
	case !modelcap.Vision(a.cfg.Model):
		b.decline = reasonNoVision
	case a.cfg.ImageLoader == nil || a.cfg.ToolImageStore == nil:
		b.decline = reasonNoStore
	default:
		b.count, b.bytes = a.historyImageBudget()
		if b.count >= maxSessionImages || b.bytes >= maxSessionImageBytes {
			b.decline = reasonBudget
		}
	}
	return b
}

// sinkCtx returns ctx with call i's sink — or with the sink CLEARED when
// viewing is off, so a parent agent's sink never leaks into a subagent's
// tools through the ctx the agent tool passes down.
func (a *Agent) sinkCtx(ctx context.Context, b *imageBatch, i int) context.Context {
	if !a.cfg.ToolImages {
		return tools.WithImageSink(ctx, nil)
	}
	return tools.WithImageSink(ctx, &tools.ImageSink{Decline: b.decline, Put: func(c tools.ImageCandidate) {
		b.mu.Lock()
		b.cands[i] = append(b.cands[i], c)
		b.mu.Unlock()
	}})
}

// Decides offers in call order and returns the user message to append after
// the batch (nil if none); a failed call gets no status line.
func (a *Agent) adjudicateToolImages(b *imageBatch, calls []deepseek.ToolCall, toolMsgs []deepseek.Message, errs []error, out chan<- Event) *deepseek.Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	var (
		markers []string
		parts   []deepseek.ImagePart
		count   = b.count
		bytes   = b.bytes
	)
	for i, cands := range b.cands {
		if len(cands) == 0 || errs[i] != nil {
			continue
		}
		tc := calls[i]
		var status []string
		for _, c := range cands {
			ev := ToolImageAttached{CallID: tc.ID, Name: tc.Function.Name, Path: c.Path,
				Width: c.Width, Height: c.Height, OrigW: c.OrigW, OrigH: c.OrigH, Reason: c.Reason}
			switch {
			case ev.Reason != "":
			case len(parts) >= maxBatchImages:
				ev.Reason = fmt.Sprintf("per-turn limit (%d) reached — read the rest next turn", maxBatchImages)
			case count+1 > maxSessionImages || bytes+int64(len(c.Data)) > maxSessionImageBytes:
				ev.Reason = reasonBudget
			default:
				asset, err := a.cfg.ToolImageStore.Put(c.Ext, c.Data)
				if err != nil {
					ev.Reason = "could not store the image: " + err.Error()
					break
				}
				ev.Asset, ev.Bytes, ev.Attached = asset, len(c.Data), true
				count, bytes = count+1, bytes+int64(len(c.Data))
				parts = append(parts, deepseek.ImagePart{Asset: asset})
				markers = append(markers, fmt.Sprintf("[image: %s%s%s %s, attached natively%s · %s]",
					c.Path, toolImageMarkerInfix, tc.Function.Name, tc.ID, dimsSuffix(c.Width, c.Height), humanBytes(len(c.Data))))
			}
			status = append(status, statusLine(ev))
			out <- ev
		}
		toolMsgs[i].Content += "\n" + strings.Join(status, "\n")
	}
	if len(parts) == 0 {
		return nil
	}
	return &deepseek.Message{
		Role:    deepseek.RoleUser,
		Content: strings.Join(markers, "\n") + a.ModeReminder(),
		Images:  parts,
	}
}

// Human attachments count too, since every image in history is re-sent; a
// missing asset counts 0 bytes.
func (a *Agent) historyImageBudget() (count int, bytes int64) {
	a.mu.RLock()
	var parts []deepseek.ImagePart
	for _, m := range a.messages {
		parts = append(parts, m.Images...)
	}
	a.mu.RUnlock() // stat outside the lock
	for _, p := range parts {
		count++
		switch {
		case p.Asset != "" && a.cfg.ToolImageStore != nil:
			if n, err := a.cfg.ToolImageStore.Size(p.Asset); err == nil {
				bytes += n
			}
		case p.URL != "":
			bytes += int64(len(p.URL)) * 3 / 4
		}
	}
	return count, bytes
}

// The status line is appended after the tool's own text, so the tool's bytes
// stay a strict prefix; both variants open with "[image ".
func statusLine(ev ToolImageAttached) string {
	if !ev.Attached {
		return "[image not attached: " + ev.Reason + "]"
	}
	s := "[image attached in the next message" + dimsSuffix(ev.Width, ev.Height)
	if ev.OrigW > 0 && (ev.OrigW != ev.Width || ev.OrigH != ev.Height) {
		s += fmt.Sprintf(" · downscaled from %dx%d", ev.OrigW, ev.OrigH)
	}
	return s + "]"
}

func dimsSuffix(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf(" · %dx%d", w, h)
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
