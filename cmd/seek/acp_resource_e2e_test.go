package main

// Card c_u2urne end-to-end through the REAL binary: `seek acp` against
// the recording fake backend (acp_image_e2e_test.go). A session/prompt
// carrying a resource_link and an embedded text resource must reach the
// model as an @-reference and an inlined <context type="file"> block —
// before the fix both were dropped and the model saw only the prose.
// initialize must also advertise promptCapabilities.embeddedContext.
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// acpResourceFixture loads testdata/acp-resource/<state>.json with the
// session cwd substituted for {{CWD_URI}}.
func acpResourceFixture(t *testing.T, state, cwd string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "acp-resource", state+".json"))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.ToSlash(cwd)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	var f struct {
		Prompt json.RawMessage `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "{{CWD_URI}}", p)), &f); err != nil {
		t.Fatal(err)
	}
	return f.Prompt
}

func TestACPResourceE2E_LinkAndEmbeddedReachModel(t *testing.T) {
	workDir := t.TempDir()
	b := newRecordingBackend(t)
	c := startACPChild(t, b.srv.URL, workDir)
	sid := c.handshake(t, workDir)

	c.rpc(t, 3, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    acpResourceFixture(t, "mixed", workDir),
	})
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", reason)
	}
	// Decode the request so the assertions see real newlines/quotes,
	// not the JSON-escaped body.
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	body := b.awaitBody(t, 60*time.Second)
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("request body: %v\n%s", err, body)
	}
	var user string
	for _, m := range req.Messages {
		if s, ok := m.Content.(string); ok && m.Role == "user" && strings.HasPrefix(s, "compare") {
			user = s
		}
	}
	link := "@" + filepath.Join("src", "linked.go")
	ctxOpen := fmt.Sprintf(`<context type="file" path=%q lines="3-4">`, filepath.Join("src", "embedded.go"))
	want := "compare\n" + link + "\nwith\n\n" + ctxOpen + "\nfunc embeddedMarker() {}\n</context>"
	// HasPrefix: seek appends its per-turn workflow reminder after the
	// prompt; what matters is the prompt's own bytes.
	if !strings.HasPrefix(user, want) {
		t.Fatalf("user message:\n got %q\nwant %q\nbody: %s", user, want, body)
	}
}

func TestACPResourceE2E_InitializeAdvertisesEmbeddedContext(t *testing.T) {
	workDir := t.TempDir()
	b := newRecordingBackend(t)
	c := startACPChild(t, b.srv.URL, workDir)
	c.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	m := c.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool {
		return rawEq(m["id"], "1")
	})
	var init struct {
		AgentCapabilities struct {
			PromptCapabilities map[string]any `json:"promptCapabilities"`
		} `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(m["result"], &init); err != nil {
		t.Fatal(err)
	}
	if init.AgentCapabilities.PromptCapabilities["embeddedContext"] != true {
		t.Fatalf("promptCapabilities = %v, want embeddedContext:true", init.AgentCapabilities.PromptCapabilities)
	}
}
