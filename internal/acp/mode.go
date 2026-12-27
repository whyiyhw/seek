package acp

// Session modes: "plan" is WorkflowPlanAnalyze, "default" is WorkflowNone or
// WorkflowPlanExecute. modeId must be an advertised mode, and each change is
// announced with `current_mode_update`.

// Mode ids seek serves. Wire vocabulary shared by the transport (tests
// assert on these literals) and the cmd/seek backend (which owns the
// mapping to permission workflows).
const (
	// ModeDefault is normal operation — no workflow ceremony.
	ModeDefault = "default"
	// ModePlan is seek's plan mode: read-only analysis until a plan is
	// approved (WorkflowPlanAnalyze).
	ModePlan = "plan"
)

// SessionMode is one entry of SessionModeState.AvailableModes.
type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// SessionModeState is the `modes` field on session/new and session/load
// results (schema: SessionModeState). Its presence IS the capability
// advertisement — there is no agentCapabilities field for modes.
type SessionModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

// SetModeParams is session/set_mode's request (schema:
// SetSessionModeRequest). ModeID must be one of the ids advertised in
// SessionModeState.AvailableModes; the cmd/seek backend enforces that.
type SetModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

// CurrentModeUpdate is sent after a mode change, including to confirm
// session/set_mode, whose response carries no mode information.
type CurrentModeUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // always "current_mode_update"
	CurrentModeID string `json:"currentModeId"`
}

// ModeSwitcher is the optional backend half of session/set_mode; without it
// the server answers -32601. Only invoked between turns, so implementations
// need no locks.
type ModeSwitcher interface {
	SetMode(p SetModeParams) error
}
