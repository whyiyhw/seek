package main

// ACP lane approvals: policy asks go out as session/request_permission. Every
// unanswered ending (timeout, disconnect, client error, no active turn)
// denies, and a request dies with its turn.

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/permission"
)

// acpApproval is the ACP-lane askFn. srv/grant/deny/timeout are wired
// once in runACP before Serve starts; turn is swapped per prompt.
type acpApproval struct {
	srv     *acp.Server
	grant   func(permission.Kind) // policy.SetAlwaysAllow
	deny    func(permission.Kind) // policy.SetAlwaysDeny
	timeout time.Duration

	mu   sync.Mutex
	turn *acpTurnScope
	seq  atomic.Int64 // permission toolCallId suffix
}

// acpTurnScope is the live prompt's context + session id.
type acpTurnScope struct {
	ctx       context.Context
	sessionID string
}

func newACPApproval(srv *acp.Server, grant, deny func(permission.Kind), timeout time.Duration) *acpApproval {
	return &acpApproval{srv: srv, grant: grant, deny: deny, timeout: timeout}
}

func (ap *acpApproval) beginTurn(ctx context.Context, sessionID string) {
	ap.mu.Lock()
	ap.turn = &acpTurnScope{ctx: ctx, sessionID: sessionID}
	ap.mu.Unlock()
}

func (ap *acpApproval) endTurn() {
	ap.mu.Lock()
	ap.turn = nil
	ap.mu.Unlock()
}

// ask adapts permission.Policy's askFn to one session/request_permission
// round-trip. Every path that is not an explicit allow returns false.
func (ap *acpApproval) ask(a permission.Action) bool {
	ap.mu.Lock()
	t := ap.turn
	ap.mu.Unlock()
	if t == nil || t.ctx.Err() != nil {
		fmt.Fprintf(os.Stderr, "acp: permission %s denied: no active turn to ask in\n", a.Kind)
		return false
	}

	id := fmt.Sprintf("perm-%d", ap.seq.Add(1))
	params := acp.RequestPermissionParams{
		SessionID: t.sessionID,
		ToolCall: acp.PermissionToolCall{
			ToolCallID: id,
			Kind:       acpPermToolKind(a.Kind),
			Title:      approvalSummary(a),
			Content:    acpPermToolContent(a),
		},
		Options: acp.PermissionOptions(),
	}
	raw, err := ap.srv.Call(t.ctx, acp.MethodRequestPermission, params, ap.timeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "acp: permission %s denied: %v\n", a.Kind, err)
		return false
	}
	switch acp.ParsePermissionOutcome(raw) {
	case acp.DecisionAllowOnce:
		return true
	case acp.DecisionAllowAlways:
		// "[a] always: <kind>" — same grant call the TUI and
		// --approval-stdin make; Check short-circuits this Kind until
		// the next SetPref/SetWorkflow resets the allowlist.
		if ap.grant != nil {
			ap.grant(a.Kind)
		}
		return true
	case acp.DecisionRejectAlways:
		if ap.deny != nil {
			ap.deny(a.Kind)
		}
		return false
	default: // reject_once / cancelled / unknown or malformed echo
		return false
	}
}

// acpPermToolKind maps permission.Kind onto the schema's ToolKind
// vocabulary ("execute"|"edit"|"read"|"other") — a UI hint for how the
// client renders the prompt.
func acpPermToolKind(k permission.Kind) string {
	switch k {
	case permission.KindBash:
		return "execute"
	case permission.KindWrite, permission.KindEdit:
		return "edit"
	case permission.KindRead:
		return "read"
	default:
		return "other"
	}
}

// acpPermToolContent carries the machine-readable detail (command / path /
// diff) as the toolCall's text content — the analogue of the JSONL
// card's command/diff fields.
func acpPermToolContent(a permission.Action) []acp.ToolCallContentWrap {
	wrap := func(text string) acp.ToolCallContentWrap {
		return acp.ToolCallContentWrap{Type: "content", Content: acp.ContentBlock{Type: "text", Text: text}}
	}
	switch a.Kind {
	case permission.KindBash:
		return []acp.ToolCallContentWrap{wrap(a.Command)}
	case permission.KindWrite, permission.KindEdit:
		if a.Display.Diff != "" {
			return []acp.ToolCallContentWrap{wrap(a.Path), wrap(a.Display.Diff)}
		}
		return []acp.ToolCallContentWrap{wrap(a.Path)}
	case permission.KindMCP:
		return []acp.ToolCallContentWrap{wrap("mcp:" + a.Display.MCPServer + "/" + a.Display.MCPTool)}
	default:
		return nil
	}
}

// Generous on purpose — an interactive user (Zed) may sit on the prompt for
// minutes — but bounded, because a client that ignores the request while
// holding stdio open would otherwise hang the turn forever (the exact failure
// mode P0-2 exists to close).
const acpPermissionTimeoutDefault = 10 * time.Minute

// acpPermissionTimeoutEnvVar overrides acpPermissionTimeoutDefault, in
// seconds (e.g. paseo unattended lanes may want 30, tests want 1).
const acpPermissionTimeoutEnvVar = "SEEK_ACP_PERMISSION_TIMEOUT"

// acpPermissionTimeoutFromEnv resolves the override. getenv is injected
// (os.Getenv in runACP, a stub in tests) — same testability posture as
// acp.YoloFromEnv. Unparseable / non-positive values keep the default.
func acpPermissionTimeoutFromEnv(getenv func(string) string) time.Duration {
	v := strings.TrimSpace(getenv(acpPermissionTimeoutEnvVar))
	if v == "" {
		return acpPermissionTimeoutDefault
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return acpPermissionTimeoutDefault
}
