package permission

import (
	"errors"
	"testing"
)

func mcpAction(tool string, readOnly bool) Action {
	return Action{
		Kind:     KindMCP,
		ReadOnly: readOnly,
		Display:  Display{MCPServer: "dsh_cua", MCPTool: tool},
	}
}

// Mutating MCP tools are dangerous: Ask consults the user, Deny refuses
// and names the tool/server, Yolo allows.
func TestMCPGate_PrefMatrix(t *testing.T) {
	pol, err := New(t.TempDir(), PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	var got Action
	allows := 0
	pol.SetAskFn(func(a Action) bool { got = a; allows++; return allows%2 == 1 })

	// Ask + user says yes.
	if err := pol.Check(mcpAction("dsh_cua__cua_run_code", false)); err != nil {
		t.Fatalf("approved MCP call denied: %v", err)
	}
	if got.Kind != KindMCP || got.Display.MCPServer != "dsh_cua" || got.Display.MCPTool != "dsh_cua__cua_run_code" || got.ReadOnly {
		t.Errorf("ask Action = %+v", got)
	}
	// Ask + user says no.
	if err := pol.Check(mcpAction("dsh_cua__cua_run_code", false)); !errors.Is(err, ErrDenied) {
		t.Fatalf("declined MCP call err = %v, want ErrDenied", err)
	}
	if allows != 2 {
		t.Errorf("askFn calls = %d, want 2", allows)
	}

	// ReadOnlyHint tools are safe: never ask, allowed under Ask.
	if err := pol.Check(mcpAction("dsh_cua__cua_get_api_reference", true)); err != nil {
		t.Fatalf("read-only MCP tool denied under Ask: %v", err)
	}
	if allows != 2 {
		t.Error("read-only MCP tool consulted askFn")
	}

	// PrefDeny refuses dangerous, allows read-only.
	pol.SetPref(PrefDeny)
	if err := pol.Check(mcpAction("dsh_cua__cua_run_code", false)); !errors.Is(err, ErrDenied) {
		t.Fatalf("PrefDeny MCP err = %v, want ErrDenied", err)
	}
	if err := pol.Check(mcpAction("dsh_cua__cua_get_api_reference", true)); err != nil {
		t.Fatalf("PrefDeny denied a read-only MCP tool: %v", err)
	}

	// PrefYolo allows everything.
	pol.SetPref(PrefYolo)
	if err := pol.Check(mcpAction("dsh_cua__cua_run_code", false)); err != nil {
		t.Fatalf("PrefYolo denied MCP tool: %v", err)
	}
}

// Plan-analyze is read-only: readOnlyHint MCP tools pass, mutating ones
// are denied even under PrefYolo.
func TestMCPGate_PlanAnalyze(t *testing.T) {
	pol, err := New(t.TempDir(), PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	pol.SetWorkflow(WorkflowPlanAnalyze)
	if err := pol.Check(mcpAction("dsh_cua__cua_get_api_reference", true)); err != nil {
		t.Fatalf("plan-analyze denied read-only MCP tool: %v", err)
	}
	if err := pol.Check(mcpAction("dsh_cua__cua_run_code", false)); !errors.Is(err, ErrDenied) {
		t.Errorf("plan-analyze mutating MCP err = %v, want ErrDenied", err)
	}
}

func TestMCPGate_SessionAllowDeny(t *testing.T) {
	pol, err := New(t.TempDir(), PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	pol.SetAlwaysAllow(KindMCP)
	if err := pol.Check(mcpAction("x", false)); err != nil {
		t.Fatalf("granted mcp denied: %v", err)
	}
	pol.SetAlwaysDeny(KindMCP)
	if err := pol.Check(mcpAction("x", false)); !errors.Is(err, ErrDenied) {
		t.Fatalf("denied mcp err = %v, want ErrDenied", err)
	}
}
