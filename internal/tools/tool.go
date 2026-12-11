// Package tools is the in-process tool registry consumed by pkg/agent.
//
// Tools are described once at startup; their wire-format JSON schema is
// frozen on first read (sync.Once) to keep the byte stream stable across
// turns — DeepSeek's prefix cache only hits when the prompt's byte prefix
// is identical, so any non-determinism in tool serialisation kills hit rate
// (PRD §4.8.1).
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Tool is the contract every in-process tool implements.
type Tool interface {
	// Name is the function name the LLM uses to invoke this tool. Must be
	// unique within a Registry and stable across releases.
	Name() string
	// Description tells the LLM when to use this tool. Goes verbatim into
	// the tool schema; keep it short and action-oriented.
	Description() string
	// Schema is the JSON Schema for the tool's arguments object. Must be
	// deterministic — the same Tool instance must return byte-identical
	// JSON every call.
	Schema() json.RawMessage
	// Execute runs the tool. raw is the JSON argument object the LLM
	// produced; tools are responsible for unmarshalling/validating.
	Execute(ctx context.Context, raw json.RawMessage) (string, error)
}

// StreamDelta is one incremental chunk emitted by a StreamingTool while
// it works. Tools without anything live-worthy to say should just
// implement Tool — most do.
//
// Reasoning=true marks the delta as a chain-of-thought trace (e.g. from
// V4 thinking-mode's reasoning_content stream) so the TUI can route it
// to the foldable reasoning region rather than the main answer area.
type StreamDelta struct {
	Delta     string
	Reasoning bool
}

// StreamingTool is an opt-in extension to Tool for tools whose
// execution takes long enough that intermediate output is valuable —
// a slow build, a multi-page fetch, or a remote call that routinely
// needs 10-60s before returning anything from Execute. The agent
// prefers ExecuteStream when the tool implements this interface and
// falls back to Execute otherwise.
//
// ExecuteStream pushes StreamDelta values via the supplied `push`
// callback. push returns a non-nil error when the agent's context has
// been cancelled; the tool should propagate it (`return "", err`)
// rather than ignoring it, otherwise an Esc interrupt won't be felt
// until the underlying stream finishes naturally.
//
// The returned string is the same value Execute would have produced
// for the same model output — it becomes the tool result message in
// history, so streaming vs non-streaming dispatch produces byte-
// identical conversation prefixes (keeps DeepSeek's prefix cache hot).
type StreamingTool interface {
	Tool
	ExecuteStream(ctx context.Context, raw json.RawMessage, push func(StreamDelta) error) (string, error)
}

// ReadOnlyTool is an opt-in marker for tools that only read data and
// never mutate the filesystem, shell, or any external state. The agent
// dispatches a batch of ReadOnlyTools concurrently when all calls in a
// turn implement this interface.
type ReadOnlyTool interface {
	Tool
	ReadOnly() bool
}

// Registry is the set of tools available to an Agent. Build it once at
// startup; it is safe for concurrent reads after the first Wire() call.
type Registry struct {
	tools  []Tool
	byName map[string]Tool

	once   sync.Once
	frozen []deepseek.Tool
	// wired records that Wire() has run at least once, i.e. the tool list
	// has already been handed to a provider and is frozen. Derived from
	// the freeze itself (no parallel bookkeeping): the ACP passthrough
	// uses it to warn when a roster arrives too late to reach the model.
	wired atomic.Bool
}

// New returns an empty registry. Use Add to insert tools.
func New() *Registry {
	return &Registry{byName: map[string]Tool{}}
}

// Add inserts a tool. Panics on duplicate name — duplicates are always a
// programming error.
func (r *Registry) Add(t Tool) *Registry {
	if _, ok := r.byName[t.Name()]; ok {
		panic("tools: duplicate tool name " + t.Name())
	}
	r.tools = append(r.tools, t)
	r.byName[t.Name()] = t
	return r
}

// Lookup returns the tool with the given name, or nil if not registered.
func (r *Registry) Lookup(name string) Tool { return r.byName[name] }

// Wire returns the tool list formatted for DeepSeek's `tools` parameter.
// The result is cached on first call; the slice is sorted by tool name so
// the wire bytes are deterministic regardless of Add() order.
func (r *Registry) Wire() []deepseek.Tool {
	r.once.Do(func() {
		r.wired.Store(true)
		sorted := make([]Tool, len(r.tools))
		copy(sorted, r.tools)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name() < sorted[j].Name() })

		r.frozen = make([]deepseek.Tool, 0, len(sorted))
		for _, t := range sorted {
			r.frozen = append(r.frozen, deepseek.Tool{
				Type: "function",
				Function: deepseek.ToolFunction{
					Name:        t.Name(),
					Description: t.Description(),
					Parameters:  t.Schema(),
				},
			})
		}
	})
	return r.frozen
}

// Wired reports whether the wire list has been frozen by a first Wire()
// call — i.e. whether a provider has already been told which tools exist.
// A tool added after that point is dispatchable but never OFFERED, so
// callers that register tools late (the ACP lane's session/new MCP
// passthrough) use this to say so instead of leaving the user guessing.
// Race-free by construction: the flag is set inside the same Once that
// builds the frozen list.
func (r *Registry) Wired() bool { return r.wired.Load() }

// Whitelist narrows the registry to only the named tools (v8·T1
// `-tools` bare-core flag). Names not currently registered are
// silently ignored — callers that need loud validation against the
// available set do it BEFORE filtering (cmd/seek exits 2 with the
// name list). An empty keep list is a no-op: the flag's "empty or
// absent = unchanged" contract lives here so every caller inherits
// it. Must run before the first Wire() freezes the wire list — same
// pre-Prompt window the deferred plan/propose/memory_observe
// registrations rely on.
func (r *Registry) Whitelist(keep []string) *Registry {
	if len(keep) == 0 {
		return r
	}
	keepSet := make(map[string]bool, len(keep))
	for _, n := range keep {
		keepSet[n] = true
	}
	filtered := make([]Tool, 0, len(r.tools))
	byName := make(map[string]Tool, len(keep))
	for _, t := range r.tools {
		if !keepSet[t.Name()] {
			continue
		}
		filtered = append(filtered, t)
		byName[t.Name()] = t
	}
	r.tools = filtered
	r.byName = byName
	return r
}

// Clear empties the registry — the `-tools=none` zero-tool sentinel
// (judge-engine PRD §2.2 缺口①: a program consumer needs a HARD empty
// tool surface, not "the smallest useful one"). Deliberately a separate
// method from Whitelist: an empty keep list there is a documented NO-OP
// (the flag's "empty or absent = full default registry" contract, which
// v8·T1's bare-core lane depends on). Conflating the two would either
// break that contract or leave the sentinel unreachable.
//
// After Clear, Wire() yields zero tools, so the provider request carries
// no `tools` field at all (deepseek.ChatRequest / the second-tier
// adapters both gate on len). Dispatch of any model-invented call fails
// with ErrUnknownTool — the intended wall. Must run before the first
// Wire(), like every other pre-freeze registry mutation.
func (r *Registry) Clear() *Registry {
	r.tools = nil
	r.byName = map[string]Tool{}
	return r
}

// Names returns registered tool names in sorted order.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.byName))
	for n := range r.byName {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Errors surfaced when an LLM-generated tool call refers to a tool that is
// not in the registry. Distinguished from execution errors so the agent can
// feed back a clear hint.
var ErrUnknownTool = errors.New("unknown tool")

// UnmarshalStrict decodes raw into v with DisallowUnknownFields, the
// shape every tool's Execute uses for its argument parse. The reason
// it's strict (vs. encoding/json's default of silently dropping
// unknown fields):
//
// LLMs occasionally guess field names — "directory" instead of "path",
// "file" instead of "path", "query" instead of "task". With the loose
// default, those typos drop on the floor and surface as "required
// field X is empty", which doesn't point at the actual mistake. The
// model wastes a turn guessing what to change.
//
// With strict parsing the error becomes `json: unknown field "..."`,
// and we wrap it with the truncated raw input + the list of valid
// fields so the next call gets it right in one shot.
//
// validFields is informational only — used to build the error
// message; not enforced beyond the json struct tags on v.
func UnmarshalStrict(toolName string, raw json.RawMessage, v any, validFields ...string) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: bad arguments: %v. Got: %s. Valid fields: %s",
			toolName, err, truncateArgs(string(raw), 200), strings.Join(validFields, ", "))
	}
	return nil
}

// MissingField is the standard "required field X is empty/missing"
// error used after a successful UnmarshalStrict. Same rationale as
// the strict parse: include the raw input + valid field list so the
// model has everything it needs to recover in one turn.
func MissingField(toolName, field string, raw json.RawMessage, validFields ...string) error {
	return fmt.Errorf("%s: %s is required. Got: %s. Valid fields: %s",
		toolName, field, truncateArgs(string(raw), 200), strings.Join(validFields, ", "))
}

func truncateArgs(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// callIDKey is the context key carrying the agent's tool-call id into an
// Execute. Tools that need to tie side state to the call (bash's ACP
// terminal runner) read it through CallIDFromContext.
type callIDKey struct{}

// WithCallID returns ctx carrying the tool-call id the agent is dispatching.
// pkg/agent sets it in dispatchTool; tests set it directly.
func WithCallID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, callIDKey{}, id)
}

// CallIDFromContext returns the tool-call id pkg/agent is dispatching, or
// "" when the call did not come from the agent loop (benchmarks, direct
// Dispatch calls, tests).
func CallIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(callIDKey{}).(string)
	return id
}

// ImageCandidate is one image a tool offers for the model to see
// (docs/prd/feature-read-vision.md §4.1). Either Data is set (fitted
// bytes, ready to store) or Reason says why it cannot be attached.
type ImageCandidate struct {
	Path          string // resolved absolute path the tool read
	Data          []byte // fitted bytes; nil when Reason is set
	Ext           string // ".png" / ".jpg" / ".webp"
	Width, Height int    // after the fit (0 when unknown)
	OrigW, OrigH  int    // source dimensions (differ when downscaled)
	Reason        string // non-empty: not attachable, and why (English, LLM-visible)
}

// ImageSink receives a tool call's image candidates. It rides the ctx,
// not an optional Tool interface, because decorators (WithRepeatGuard)
// would drop an interface they do not re-export; a ctx value passes
// through any wrapper. pkg/agent installs one per call and adjudicates
// the candidates in call order after the batch.
type ImageSink struct {
	// Decline, when non-empty, is why nothing will be attached anyway
	// (e.g. a non-vision model): the tool reports the hit with this
	// Reason and skips the decode.
	Decline string
	Put     func(ImageCandidate)
}

type imageSinkKey struct{}

// WithImageSink returns ctx carrying s. A nil s CLEARS any sink an
// outer agent installed: pkg/agent sets it on every dispatch, so a
// subagent's read can never feed its image into the parent's batch.
func WithImageSink(ctx context.Context, s *ImageSink) context.Context {
	if s == nil && ctx.Value(imageSinkKey{}) == nil {
		return ctx
	}
	return context.WithValue(ctx, imageSinkKey{}, s)
}

// ImageSinkFrom returns the sink for this call, or nil (no viewing: the
// tool's output must stay exactly what it was before images existed).
func ImageSinkFrom(ctx context.Context) *ImageSink {
	s, _ := ctx.Value(imageSinkKey{}).(*ImageSink)
	if s == nil || s.Put == nil {
		return nil
	}
	return s
}

// Dispatch runs a single tool call and returns its result (or error).
// Lookup-fail is wrapped with ErrUnknownTool so callers can distinguish.
func (r *Registry) Dispatch(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	t := r.Lookup(name)
	if t == nil {
		return "", fmt.Errorf("%w: %s (known: %v)", ErrUnknownTool, name, r.Names())
	}
	return t.Execute(ctx, raw)
}
