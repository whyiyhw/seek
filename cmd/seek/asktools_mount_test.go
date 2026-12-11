package main

// asktools_mount_test.go pins the mount set of the two picker tools
// (card c_agq2v4, tools-subtraction 4/4).
//
// The premise: askPolicy is born ModeDisabled and every headless lane
// leaves it there, so ask_user/propose can only ever answer ErrDisabled
// there — the schema bytes ride every request for nothing and any call
// costs a turn. The 2026-12-09 OpenDesign three-arm ablation (c_bf4q4x)
// measured the consequence: a registry without those two tools (plus
// references/schedule_wakeup, since deleted) passed 55/60 against the
// full registry's 51/60 at 85% of the median cost.
//
// So the mount set is now lane-gated (asktools_lane.go):
//
//	headless (-p / -json / piped / rpc / benchmark / dream / goal /
//	          autopilot)  → neither tool, and the prompt drops the
//	          ask_user description + plan-mode reminders speak prose
//	TUI                       → both tools, prompt bytes unchanged
//	ACP                       → both tools ALWAYS (the lane arms the
//	          policy at initialize iff the client can render a form,
//	          and a client that cannot keeps ErrDisabled — which only
//	          works if the tools are mounted so the model gets a
//	          structured "rephrase" instead of "unknown tool")
//
// Everything here drives the REAL binary against an httptest backend and
// asserts on the WIRE (the request body's tools array, and the system
// prompt it carries) — the two things the prefix cache and the model
// actually see. Sandbox-only: fake key, temp SEEK_HOME/HOME, no network.

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// toolsCapture is an httptest backend that records the FIRST request's
// decoded shape: the tools array (by name) and the system prompt.
type toolsCapture struct {
	srv   *httptest.Server
	mu    sync.Mutex
	tools []string
	body  string
	// userText is the first USER message of the first request — where the
	// per-turn mode reminder rides (plan-analyze/plan-execute wording is
	// appended there, not to the system prompt).
	userText string
	loadOK   bool
}

const toolsCaptureSSE = "data: {\"choices\":[{\"delta\":{\"content\":\"ok.\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\n" +
	"data: [DONE]\n\n"

func newToolsCapture(t *testing.T) *toolsCapture {
	t.Helper()
	c := &toolsCapture{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		names := make([]string, 0, len(req.Tools))
		if err := json.Unmarshal(raw, &req); err == nil {
			for _, tl := range req.Tools {
				names = append(names, tl.Function.Name)
			}
			c.mu.Lock()
			if !c.loadOK {
				c.tools = names
				for _, m := range req.Messages {
					switch m.Role {
					case "system":
						c.body = m.Content
					case "user":
						c.userText = m.Content
					}
				}
				c.loadOK = true
			}
			c.mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, toolsCaptureSSE)
	}))
	t.Cleanup(c.srv.Close)
	return c
}

// snapshot returns the first request's tool names, system prompt and
// first user message once the backend has seen one.
func (c *toolsCapture) snapshot(t *testing.T) (tools []string, systemPrompt string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		if c.loadOK {
			tools, systemPrompt = c.tools, c.body
			c.mu.Unlock()
			return tools, systemPrompt
		}
		c.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("backend captured no request within 30s")
	return nil, ""
}

// userMessage returns the first request's first user message text — the
// carrier of the per-turn mode reminder.
func (c *toolsCapture) userMessage(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		if c.loadOK {
			u := c.userText
			c.mu.Unlock()
			return u
		}
		c.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("backend captured no request within 30s")
	return ""
}

func hasTool(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// hermeticEnv is the isolating env every child here runs under: no
// ambient credentials, no MCP config, no skills, no project-md.
func hermeticEnv(workDir string, extra ...string) []string {
	env := append(os.Environ(),
		"SEEK_HOME="+workDir,
		"HOME="+workDir,
		"OPENAI_API_KEY=e2e-key",
		"OPENCODE_API_KEY=",
		"ANTHROPIC_API_KEY=",
		"GEMINI_API_KEY=",
		"GLM_API_KEY=",
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
		"SEEK_REMOTE_GUARD=",
		// bubbletea renders against the terminal description; a child
		// with no TERM paints nothing (the pty test would then skip for
		// the wrong reason).
		"TERM=xterm-256color",
		"COLORTERM=false",
		"NO_COLOR=1",
	)
	return append(env, extra...)
}

// TestAskToolsMount_PrintLaneHasNeither is acceptance ①: a -p run's
// request body carries no ask_user and no propose, and the system prompt
// it carries does not describe the picker (no instruction pointing at a
// tool that does not exist).
func TestAskToolsMount_PrintLaneHasNeither(t *testing.T) {
	workDir := t.TempDir()
	b := newToolsCapture(t)
	bin := buildSeekBin(t)
	cmd := exec.Command(bin,
		"-p", "hi", "--json",
		"--provider", "compatible",
		"--base-url", b.srv.URL+"/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-save", "--no-cron-tick", "--no-project-md",
	)
	cmd.Dir = workDir
	cmd.Env = hermeticEnv(workDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("print lane run failed: %v\n%s", err, out)
	}

	tools, sp := b.snapshot(t)
	for _, banned := range []string{"ask_user", "propose"} {
		if hasTool(tools, banned) {
			t.Errorf("print lane mounted %q — a headless lane has no picker, so the tool can only answer ErrDisabled; tools = %v", banned, tools)
		}
	}
	// The system prompt must not describe the tool either: an instruction
	// naming an unmounted tool is an invitation to an "unknown tool" turn.
	if strings.Contains(sp, "- ask_user(question") {
		t.Errorf("print lane's system prompt still describes ask_user:\n%s", sp)
	}
	// Sanity: the rest of the registry is intact — this is a subtraction
	// of exactly two tools, not a broken registry.
	for _, want := range []string{"read", "grep", "bash", "edit", "write", "list_dir", "plan"} {
		if !hasTool(tools, want) {
			t.Errorf("print lane is missing %q — the subtraction must be exact; tools = %v", want, tools)
		}
	}
}

// TestAskToolsMount_PlanLaneSpeaksProse is the -plan half of acceptance
// ①: the same headless lane in plan mode must NOT be told to call
// propose(). The reminder it carries asks for the plan as prose instead.
func TestAskToolsMount_PlanLaneSpeaksProse(t *testing.T) {
	workDir := t.TempDir()
	b := newToolsCapture(t)
	bin := buildSeekBin(t)
	cmd := exec.Command(bin,
		"-p", "explore", "--json", "-plan",
		"--provider", "compatible",
		"--base-url", b.srv.URL+"/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-save", "--no-cron-tick", "--no-project-md",
	)
	cmd.Dir = workDir
	cmd.Env = hermeticEnv(workDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("plan lane run failed: %v\n%s", err, out)
	}

	tools, sp := b.snapshot(t)
	for _, banned := range []string{"ask_user", "propose"} {
		if hasTool(tools, banned) {
			t.Errorf("plan lane mounted %q; tools = %v", banned, tools)
		}
	}
	if !hasTool(tools, "plan") {
		t.Errorf("plan tool should stay mounted (progress tracking is read-only bookkeeping); tools = %v", tools)
	}
	if strings.Contains(sp, "- ask_user(question") {
		t.Errorf("plan lane's system prompt still describes ask_user:\n%s", sp)
	}
	// Second half of the same assertion: NOTHING the model sees may point it
	// at the unmounted picker. The system prompt and the per-turn user
	// message are the only two carriers; both are checked here, because the
	// pre-fix wording lived in both ("Call propose(problem, steps) …" in the
	// plan-analyze reminder, the ask_user block in the prompt).
	//
	// The reminder WORDING itself (prose vs propose()) is pinned as a unit
	// test in pkg/agent (modeReminderFor): the headless print lane sets no
	// per-message mode label, so the wire carries the system prompt's mode
	// line only.
	// Scope: the "Available tools:" block — the only prompt segment this
	// card owns. The SKILLS manifest appended after it carries the skills'
	// own description text (the plan-mode skill's one-liner mentions
	// ask_user); that is user content, mounted only when the model asks for
	// it, and rewriting vendored text is not this lane's business.
	toolsBlock := sp
	if i := strings.Index(toolsBlock, "Available tools:"); i >= 0 {
		if j := strings.Index(toolsBlock[i:], "\n\nWorkflow:"); j >= 0 {
			toolsBlock = toolsBlock[i : i+j]
		}
	}
	for _, banned := range []string{"propose(", "ask_user", "ask the user with"} {
		if strings.Contains(toolsBlock, banned) {
			t.Errorf("plan lane's tool block still points at %q:\n%s", banned, toolsBlock)
		}
		if strings.Contains(b.userMessage(t), banned) {
			t.Errorf("plan lane's user message still points at %q", banned)
		}
	}
}

// TestAskToolsMount_ACPLaneHasBoth is the ACP half of acceptance ① at
// the wire level: an ACP session whose client advertises elicitation.form
// must carry both tools in the request body (the lane arms the policy at
// initialize; if the tools were unmounted the handshake could arm
// nothing).
func TestAskToolsMount_ACPLaneHasBoth(t *testing.T) {
	workDir := t.TempDir()
	b := newToolsCapture(t)
	c := startACPChild(t, b.srv.URL, workDir)
	sid := c.handshakeWithFormElicitation(t, workDir)

	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]string{{"type": "text", "text": "hi"}},
	})

	tools, sp := b.snapshot(t)
	for _, want := range []string{"ask_user", "propose"} {
		if !hasTool(tools, want) {
			t.Errorf("ACP lane (client advertises elicitation.form) is missing %q — the form lane must be able to ask; tools = %v", want, tools)
		}
	}
	if !strings.Contains(sp, "- ask_user(question") {
		t.Errorf("ACP lane's system prompt must still describe the picker:\n%s", sp)
	}
}

// TestMountsAskTools_LaneMatrix is the pure-function table: every lane
// seek has, and which way each must resolve. Cheap, and it documents the
// decision in one place.
func TestMountsAskTools_LaneMatrix(t *testing.T) {
	cases := []struct {
		name                            string
		jsonOut                         bool
		prompt                          string
		benchmarkTask                   string
		rpcMode, dream, acp, auto, goal bool
		want                            bool
	}{
		{"tui", false, "", "", false, false, false, false, false, true},
		{"print -p", false, "hi", "", false, false, false, false, false, false},
		{"json", true, "", "", false, false, false, false, false, false},
		{"benchmark", false, "", "task", false, false, false, false, false, false},
		{"rpc", false, "", "", true, false, false, false, false, false},
		{"dream", false, "", "", false, true, false, false, false, false},
		{"acp", false, "", "", false, false, true, false, false, true},
		{"autopilot", false, "", "", false, false, false, true, false, false},
		{"goal", false, "", "", false, false, false, false, true, false},
		// ACP wins over every other flag: it is a positional subcommand,
		// so the others cannot normally coexist, but the precedence is
		// spelled out rather than left accidental.
		{"acp beats json", true, "", "", false, false, true, false, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mountsAskTools(c.jsonOut, c.prompt, c.benchmarkTask, c.rpcMode, c.dream, c.acp, c.auto, c.goal)
			if got != c.want {
				t.Errorf("mountsAskTools(%s) = %v, want %v", c.name, got, c.want)
			}
		})
	}
}

// TestAgentConfigsCarryAskTools is a source guard: every agent.New in
// main.go builds a TOP-LEVEL agent over the process registry, so each
// must pass AskTools explicitly. A missing field is a silent zero-value
// false — the TUI RebuildAgent path (/reset, /new) once did exactly that,
// and a later /plan then told the model "no approval picker" while
// propose was mounted. (Subagents live in subagent_glue.go and never
// carry ask_user, so they are out of scope here.)
func TestAgentConfigsCarryAskTools(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "New" {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "agent" || len(call.Args) != 1 {
			return true
		}
		lit, ok := call.Args[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		found++
		for _, el := range lit.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "AskTools" {
					return true
				}
			}
		}
		t.Errorf("%s: agent.New(agent.Config{...}) without AskTools — zero value would word plan reminders as picker-less", fset.Position(call.Pos()))
		return true
	})
	if found < 2 {
		t.Fatalf("expected ≥2 agent.New(agent.Config{...}) sites in main.go, found %d — guard went blind", found)
	}
}
