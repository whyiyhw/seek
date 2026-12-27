// pre_prompt_inject is the single opt-in exception to "shell hook stdout never
// enters the prompt"; its deny paths drop the injection, never the turn.

package hooks

import (
	"context"
	"fmt"
	"strings"

	"github.com/whyiyhw/seek/internal/hooksconfig"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// InjectRunner is a separate type so registration order can place it after the
// in-process PrePrompt hooks.
type InjectRunner struct {
	r *ShellRunner
}

// InjectHook returns the injection face of the runner. The wiring layer
// registers the result only when HasInjectHooks is true.
func (r *ShellRunner) InjectHook() *InjectRunner { return &InjectRunner{r: r} }

// HasInjectHooks reports whether at least one pre_prompt_inject hook is
// configured and not statically skipped. Used by main.go to decide
// whether the face is worth a Registry slot.
func (r *ShellRunner) HasInjectHooks() bool {
	if r == nil {
		return false
	}
	for _, h := range r.cfg.PrePromptInject {
		if h.SkipReason == "" {
			return true
		}
	}
	return false
}

// OnPrePrompt never returns an error and never touches UserText (shell must
// not rewrite the user's message).
func (ir *InjectRunner) OnPrePrompt(ctx context.Context, in PrePromptIn) (PrePromptOut, error) {
	return ir.r.runInject(ctx), nil
}

func (r *ShellRunner) runInject(ctx context.Context) PrePromptOut {
	var prepend []deepseek.Message
	for _, h := range r.cfg.PrePromptInject {
		if h.SkipReason != "" {
			// Same skip semantics as the OnPreToolUse dispatch site.
			r.writeAudit(hooksconfig.AuditEntry{
				Event:    hooksconfig.EventPrePromptInject,
				Hook:     h.Name,
				ExitCode: -1,
				Reason:   "skipped: " + h.SkipReason,
			})
			continue
		}
		env := r.baseEnv(hooksconfig.EventPrePromptInject)
		stdout, entry, timedOut := r.execHook(ctx, h, "", "", env)
		if timedOut || entry.ExitCode != 0 {
			// Deny path for the INJECTION: stdout is discarded, the
			// turn is not blocked, the next hook still runs.
			r.writeAudit(entry)
			continue
		}
		// defaultExec right-trims newlines; trim again so the wrap
		// format holds under any executor seam (tests, future
		// transports) — no blank line before </context>.
		content := strings.TrimRight(stdout, "\n")
		if max := h.EffectiveMaxBytes(); len(content) > max {
			content = content[:max] + truncationMarker
			entry.InjectedBytes = len(content)
			entry.Reason = fmt.Sprintf("truncated at max_bytes=%d", max)
		} else {
			entry.InjectedBytes = len(content)
		}
		r.writeAudit(entry)
		if content == "" {
			continue
		}
		prepend = append(prepend, deepseek.Message{
			Role: deepseek.RoleUser,
			Content: fmt.Sprintf("<context type=\"hook\" name=%q>\n%s\n</context>",
				h.Name, content),
		})
	}
	return PrePromptOut{Prepend: prepend}
}
