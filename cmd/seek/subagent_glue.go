package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/whyiyhw/seek/internal/bgjob"
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/fsobserve"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/sandbox"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/tools/bash"
	"github.com/whyiyhw/seek/internal/tools/edit"
	"github.com/whyiyhw/seek/internal/tools/grep"
	"github.com/whyiyhw/seek/internal/tools/listdir"
	"github.com/whyiyhw/seek/internal/tools/read"
	"github.com/whyiyhw/seek/internal/tools/write"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// ----- v5 柱 G subagent glue -----

// subagentRunnerOpts captures everything buildSubagentRunner needs
// to close over. Kept as a named struct (rather than a long
// parameter list) so future additions don't churn the call site.
type subagentRunnerOpts struct {
	client    *deepseek.Client
	provider  llm.Provider
	parentReg *tools.Registry
	// A lazy closure because the parent's registry grows after Manager
	// construction. The child must never see the background Notifier, or it
	// would drain the parent's pending notices. nil = no hooks.
	hooksFn     func() *hooks.Registry
	maxTokens   int
	maxTurns    int
	getModel    func() string
	getEffort   func() string
	temperature *float64
	safetyCheck string
	// routes maps lane names to child backends. A lane is present only when
	// its API key exists, so a named lane without a key fails the spawn
	// instead of silently running on the parent's lane.
	routes map[string]subagentRoute
	// bashGuard, when non-nil, wraps the child's bash with the same no-remote
	// guard the main agent mounts.
	bashGuard   func(command string) (deny bool, reason string)
	bashSandbox bool
	// bashSandboxYolo: the child's bash jails itself only if the child
	// policy's own preference is yolo. Superseded by bashSandbox.
	bashSandboxYolo bool
	// Subagents run the same env scrub as the parent: an unattended child is
	// where a leaked credential is least likely to be noticed.
	bashEnvKeep []string
	bgMgr       *bgjob.Manager
	// read-vision (docs/prd/feature-read-vision.md §8): without the
	// loader and store the child's read declines in-band instead of
	// showing the image to a vision child.
	imageLoader    deepseek.ImageLoader
	toolImages     bool
	toolImageStore agent.ToolImageStore
}

// Exactly one of client / provider is set, mirroring agent.Config's two-path
// contract: client = first-class DeepSeek, provider = a pkg/llm lane (GLM
// rides pkg/llm/compatible with the pinned bigmodel.cn endpoint).
type subagentRoute struct {
	client   *deepseek.Client
	provider llm.Provider
}

// Explicit lane names only, no key probing: a lane is in the table iff its key
// exists. baseURLFlag also governs child routes, otherwise children silently
// bill the wrong endpoint.
func buildSubagentRoutes(parentClient *deepseek.Client, baseURLFlag string) map[string]subagentRoute {
	cfg, _ := config.Load()
	routes := make(map[string]subagentRoute)
	if parentClient != nil {
		routes[subagent.ProviderDeepSeek] = subagentRoute{client: parentClient}
	} else if k := config.KeyFor(cfg, "deepseek"); k != "" {
		// Parent session runs a second-tier lane; deepseek routing is
		// still available when its key is configured.
		routes[subagent.ProviderDeepSeek] = subagentRoute{client: deepseek.New(deepseek.WithAPIKey(k))}
	}
	if k := config.KeyFor(cfg, "glm"); k != "" {
		routes[subagent.ProviderGLM] = subagentRoute{
			provider: newGLMProvider(cfg, k, baseURLFlag),
		}
	}
	if k := config.KeyFor(cfg, "opencode"); k != "" {
		routes[subagent.ProviderOpenCode] = subagentRoute{
			provider: newOpenCodeProvider(cfg, k, baseURLFlag),
		}
	} else if p, err := newOpenCodeOAuthProvider(cfg, baseURLFlag); err == nil {
		// Browser-login credentials count for children too — otherwise a
		// parent on the OAuth lane couldn't route explore/plan subagents
		// to it, which is the lane's main cost argument.
		routes[subagent.ProviderOpenCode] = subagentRoute{provider: p}
	}
	if k := config.KeyFor(cfg, "opendesign"); k != "" {
		routes[subagent.ProviderOpenDesign] = subagentRoute{
			provider: newOpenDesignProvider(cfg, k, baseURLFlag),
		}
	}
	return routes
}

// The child's file tools and bash are rebuilt on the child policy; other tools
// are the parent's instances, some holding the parent's policy, so read-only
// agent types rely on the ToolNames whitelist. Transcript writing is
// best-effort.
func writeSubagentTranscript(job subagent.RunnerJob, msgs []deepseek.Message, model string, usage deepseek.Usage, turns int) {
	subSess := session.New(model, job.Policy.Cwd(), job.SystemPrompt, true, false)
	subSess.ID = job.SubSid
	subSess.Messages = msgs
	subSess.Turns = turns
	subSess.Usage = usage
	transcriptPath := filepath.Join(job.SessionDir, "transcript.jsonl")
	if err := session.SaveTo(transcriptPath, subSess); err != nil {
		fmt.Fprintf(os.Stderr, "subagent transcript save (%s): %v\n", job.SubSid, err)
	}
}

func buildSubagentRunner(opts subagentRunnerOpts) subagent.Runner {
	return func(ctx context.Context, job subagent.RunnerJob) (subagent.RunnerResult, error) {
		client, provider, model := opts.client, opts.provider, opts.getModel()
		if job.Provider != "" {
			r, ok := opts.routes[job.Provider]
			if !ok {
				return subagent.RunnerResult{}, fmt.Errorf(
					"provider %q has no configured API key — set its env var / config entry, or omit provider to inherit the parent lane", job.Provider)
			}
			client, provider = r.client, r.provider
			model = job.Model // non-empty by ResolveRoute contract
		}

		// Policy-bearing tools must be rebuilt with the child policy: reusing
		// the parent's instances silently breaks worktree isolation.
		childReg := tools.New()
		// A per-subagent observation set: inheriting the parent's would let
		// the child blind-overwrite a file in a tree it never read.
		childObserved := fsobserve.New()
		// Loop reminders count per conversation, and a subagent never has
		// ask_user to be pointed at.
		childRepeats := tools.NewRepeatGuard().WithAskTools(false)
		for _, name := range job.ToolNames {
			switch name {
			case "read":
				childReg.Add(read.New(job.Policy).WithObserver(childObserved))
			case "grep":
				childReg.Add(tools.WithRepeatGuard(grep.New(job.Policy), childRepeats))
			case "list_dir":
				childReg.Add(tools.WithRepeatGuard(listdir.New(job.Policy), childRepeats))
			case "write":
				childReg.Add(write.New(job.Policy).WithObserver(childObserved))
			case "edit":
				childReg.Add(edit.New(job.Policy).WithObserver(childObserved))
			case "bash":
				// 柱 N: deny remote ops; 柱 O: OS-sandbox to this worktree.
				bt := bash.New(job.Policy).WithEnvPassthrough(opts.bashEnvKeep)
				if opts.bgMgr != nil {
					bt = bt.WithBackground(opts.bgMgr)
				}
				if opts.bashGuard != nil {
					// The policy already bound this to the run's lane, so
					// the refusal names it — and it is nil when
					// remote_guard leaves that lane unguarded.
					bt = bt.WithDeny(opts.bashGuard)
				}
				if opts.bashSandbox {
					if wt := job.Policy.CWD(); wt != "" && sandbox.Available() {
						bt = bt.WithSandbox(sandbox.Options{WritableDirs: []string{wt}})
					}
				} else if opts.bashSandboxYolo {
					// The gate is on the child policy, so the jail follows the
					// pref the child was spawned with, not the parent's live
					// value.
					bt = bt.WithSandboxGate(bash.YoloSandboxGate(job.Policy))
				}
				childReg.Add(bt)
			default:
				if t := opts.parentReg.Lookup(name); t != nil {
					childReg.Add(t)
				}
			}
		}

		// Hooks are shared with the parent (pre_tool deny and audit apply to
		// subagents), resolved through hooksFn so parent-only hooks stay
		// excluded.
		var childHooks *hooks.Registry
		if opts.hooksFn != nil {
			childHooks = opts.hooksFn()
		}
		sub, err := agent.New(agent.Config{
			Client:          client,
			Provider:        provider,
			Model:           model,
			Effort:          opts.getEffort(),
			Temperature:     opts.temperature,
			SafetyCheck:     opts.safetyCheck,
			SystemPrompt:    job.SystemPrompt,
			InitialMessages: job.PriorMessages,
			Tools:           childReg,
			MaxTokens:       opts.maxTokens,
			MaxTurns:        opts.maxTurns,
			Hooks:           childHooks,
			SessionID:       func() string { return job.SubSid },
			// The child's model decides (modelcap) whether it sees
			// images; a route may move it to a non-vision lane.
			ImageLoader:    opts.imageLoader,
			ToolImages:     opts.toolImages,
			ToolImageStore: opts.toolImageStore,
		})
		if err != nil {
			return subagent.RunnerResult{}, fmt.Errorf("subagent agent.New: %w", err)
		}

		// The child Tracker is already adopted by the parent, so its cost
		// reaches the status bar without further plumbing.
		var (
			totalUsage deepseek.Usage
			turnCount  int
			lastErr    error
		)
		// The pump is a no-op unless this turn installed a sink (ACP only);
		// background children derive from SessionCtx and never see it.
		progress := newSubagentProgressPump(ctx, job.SubSid)
		events := sub.Prompt(ctx, job.UserPrompt)
		for ev := range events {
			switch e := ev.(type) {
			case agent.MessageDelta:
				progress.write(e.Delta)
			case agent.ToolExecStart:
				progress.note("→ " + e.Name)
			case agent.ToolDelta:
				progress.write(e.Delta)
			case agent.TurnEnd:
				// Effective model, not the parent's — a GLM-routed child
				// prices at the GLM card (pricing.Cost keys off the model
				// id; NoOffPeakDiscount keeps flat-rate lanes flat).
				job.Tracker.Record(e.Usage, model, pricing.CurrentTier(time.Now()))
				progress.flush()
			case agent.AgentEnd:
				totalUsage = e.Usage
				turnCount = e.Turns
			case agent.ErrorEvent:
				lastErr = e.Err
			}
		}
		progress.flush()
		if lastErr != nil {
			return subagent.RunnerResult{}, lastErr
		}
		if ctx.Err() != nil {
			return subagent.RunnerResult{}, ctx.Err()
		}

		msgs := sub.Messages()
		var summary string
		for _, msg := range slices.Backward(msgs) {
			if msg.Role == deepseek.RoleAssistant && len(msg.ToolCalls) == 0 {
				summary = msg.Content
				break
			}
		}
		if summary == "" {
			return subagent.RunnerResult{}, fmt.Errorf("subagent produced no terminal assistant message")
		}

		writeSubagentTranscript(job, msgs, model, totalUsage, turnCount)

		return subagent.RunnerResult{
			Summary: summary,
			Tokens: subagent.Tokens{
				Prompt:     totalUsage.PromptTokens,
				Completion: totalUsage.CompletionTokens,
				CacheHit:   totalUsage.PromptCacheHitTokens,
			},
			Turns: turnCount,
		}, nil
	}
}
