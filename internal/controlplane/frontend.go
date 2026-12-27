// Package controlplane is seek's remote control plane: a long-running serve
// process that makes seek reachable from any chat channel and routes each
// conversation to a bound project directory.
package controlplane

import "context"

// Implementations must be safe for concurrent use: the plane calls Run from
// one goroutine per frontend but Send from executor goroutines.
type Frontend interface {
	// Name returns the stable channel identifier ("feishu"), used in
	// logs, config and as the ConvID prefix. Must be non-empty and
	// constant for the lifetime of the frontend.
	Name() string

	// Run owns its own transport including reconnects; it returns only on
	// ctx.Done or terminal transport failure. Returning an error means the
	// plane should treat the frontend as down (and may rebuild it).
	Run(ctx context.Context, in chan<- Inbound) error

	// Best-effort with a single retry — the same posture as internal/routines
	// webhook delivery. A failed Send drops the reply (the next inbound still
	// works); it must never panic the executor.
	Send(ctx context.Context, conv ConvID, r Reply) error
}

// Frontends that don't implement it keep the exact one-reply-per-inbound
// behaviour; the web frontend (W1.4) is the first implementation.
type StreamSender interface {
	// Called from the executor's stdout reader goroutine, so implementations
	// must be safe for concurrent use with Send (the port's own posture).
	// Best-effort, same as Send: an error is logged and dropped by the router,
	// never propagated into the run.
	SendStream(ctx context.Context, conv ConvID, ev RunEvent) error
}

// A frontend that can put a permission question in front of a human implements
// it; the router then hands the run an ApprovalRouter, which is what turns
// `seek -p --approval-stdin` on for the child. Frontends without an approval
// surface (fake) never implement it, so their child argv and deny-by-default
// posture stay byte-identical.
type ApprovalFrontend interface {
	// ApprovalRoute returns a per-run router. The executor registers
	// each approval_request's decision sink on it before the event is
	// emitted and cancels the run's leftovers when the attempt ends.
	ApprovalRoute() ApprovalRouter
}

// The frontend prefix keeps bindings and serialisation queues from colliding
// across channels — the same native chat id on two frontends is two distinct
// conversations (D-C1).
type ConvID string

// convSep separates the frontend name from the channel-native id.
const convSep = ":"

// NewConvID builds "<frontend>:<native>". Both parts must be non-empty;
// an empty part yields "" so an invalid id cannot silently become a
// binding key (callers treat "" as absent).
func NewConvID(frontend, native string) ConvID {
	if frontend == "" || native == "" {
		return ""
	}
	return ConvID(frontend + convSep + native)
}

// FrontendName returns the frontend prefix of the id, or "" when the id
// is malformed (missing or empty prefix — e.g. ":oc_1", "oc_1", "").
func (c ConvID) FrontendName() string {
	fe, _, ok := c.split()
	if !ok {
		return ""
	}
	return fe
}

// Native returns the channel-native conversation id (everything after
// the first separator — native ids may themselves contain ':'), or ""
// when the id is malformed.
func (c ConvID) Native() string {
	_, native, ok := c.split()
	if !ok {
		return ""
	}
	return native
}

// split parses "<frontend>:<native>" and reports whether both parts
// are present. First-separator split: the native id may contain ':' but
// the frontend name may not.
func (c ConvID) split() (frontend, native string, ok bool) {
	if c == "" {
		return "", "", false
	}
	for i := 0; i < len(c); i++ {
		if c[i] == convSep[0] {
			fe, nat := string(c[:i]), string(c[i+1:])
			if fe == "" || nat == "" {
				return "", "", false
			}
			return fe, nat, true
		}
	}
	return "", "", false
}

type Inbound struct {
	Conv     ConvID // frontend-agnostic conversation key
	Text     string // user message (command or prompt)
	Sender   string // opaque sender id (single-user v1: unused)
	EventID  string // channel-native event id, dedup key
	DirectAt bool   // should trigger: p2p true / group @bot true / group chatter false
}

// Reply is the plane's answer to one Inbound, delivered via
// Frontend.Send. v1 is plain text; the frontend handles chunking.
// Rich cards / streaming updates are future work (§8).
type Reply struct {
	Text string
}
