package agent

// Read-vision (docs/prd/feature-read-vision.md): a tool that read an image
// offers it through a ctx-carried sink (tools.ImageSink); after the batch
// the agent adjudicates every offer IN CALL ORDER, stores the attached
// ones as assets, appends one status line to each offering tool result,
// and appends ONE user message carrying the images right after the
// batch's tool messages — the commitInjected insertion point, so every
// prior byte stays put and the prefix cache keeps hitting.
//
// Why a user message: every lane already encodes images on user messages
// (DeepSeek's toWire, openai's image_url array, anthropic's image block,
// gemini's inlineData) and none on tool messages — probed 2026-12-11, an
// image_url inside a tool message is accepted with a 200 and silently
// ignored on both DeepSeek direct and OpenDesign (PRD §9 P4).
//
// No new state: the session budget is folded from the transcript on each
// adjudication, and "this user message was machine-appended" is folded
// from its Content (IsToolImageMessage). schema_version stays 3.

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// ToolImageStore persists the fitted bytes of a tool-read image as a
// content-addressed asset (cmd/seek backs it with internal/assets, the
// same library human-attached images use) and sizes stored assets for
// the session budget fold.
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

// toolImageMarkerInfix is what tells a machine-appended image message
// from a human attachment ("[image: name — attached natively …]", the
// same family prefix). Wire format: replay, export and the transcript
// consumers fold "not the human's words" from it.
const toolImageMarkerInfix = " — from "

// IsToolImageMessage reports whether m is the user message read-vision
// appended after a tool batch, not something the human wrote. It holds
// after /model strips the images (WithoutImages): the Content is the
// record. One case of MachineUserKind — session readers call
// IsMachineUserMessage, not this.
func IsToolImageMessage(m deepseek.Message) bool {
	if m.Role != deepseek.RoleUser || !strings.HasPrefix(m.Content, "[image: ") {
		return false
	}
	first, _, _ := strings.Cut(m.Content, "\n")
	return strings.Contains(first, toolImageMarkerInfix) && strings.Contains(first, ", attached natively")
}

// imageBatch collects one tool batch's offers, indexed by call. Read-only
// calls run concurrently, so Put is locked; the ORDER of adjudication
// comes from the call index, never from arrival.
type imageBatch struct {
	mu    sync.Mutex
	cands [][]tools.ImageCandidate
	// decline is the batch-wide refusal, decided once before dispatch
	// so a refused read skips its decode; count/bytes is the session
	// budget folded from the history at that point (nothing appends
	// to history while the batch runs, so the fold stays exact).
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

// adjudicateToolImages decides every offer in call order, appends the
// status lines to toolMsgs in place, emits one ToolImageAttached per
// offer, and returns the user message to append after the batch (nil
// when nothing was attached). A call that failed gets nothing: its
// result is the error text.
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

// historyImageBudget folds the session's image count and bytes from the
// transcript — human attachments included, since every image in history
// is re-sent on every request. A missing asset counts 0 bytes (it will
// not be sent: ResolveImages drops it in-band).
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

// statusLine is the one line appended to the offering tool result. It
// follows the tool's own text (the c_vwxtsx description line), so the
// tool's bytes stay a strict prefix — wire-format rule for parsed
// strings. Both variants open with "[image ".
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
