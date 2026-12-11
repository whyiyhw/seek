package acp

// Wire-only session/update variants seek emits beyond the streamed turn:
// the agent plan, the slash-command inventory and session metadata.
// Shapes are the @agentclientprotocol/sdk schema's own (Plan / PlanEntry,
// AvailableCommandsUpdate / AvailableCommand / UnstructuredCommandInput,
// SessionInfoUpdate) — nothing here is a seek extension. None of them
// touches an LLM request: they describe state to the client, they never
// feed the model.

// Plan entry statuses (schema PlanEntryStatus). seek's plan tool has a
// fourth state, "skipped", which the protocol lacks; the cmd/seek mapper
// folds it into completed (the step is settled, not pending).
const (
	PlanPending    = "pending"
	PlanInProgress = "in_progress"
	PlanCompleted  = "completed"
)

// PlanEntry is one row of an ACP plan (schema PlanEntry: content,
// priority and status are all required).
type PlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority"` // high | medium | low
	Status   string `json:"status"`   // pending | in_progress | completed
}

// PlanUpdate is the `plan` session/update. The client REPLACES its whole
// plan with every update (schema: "the agent must send a complete list of
// all entries"), so an empty Entries is how a plan is cleared.
type PlanUpdate struct {
	SessionUpdate string      `json:"sessionUpdate"` // always "plan"
	Entries       []PlanEntry `json:"entries"`
}

// NewPlanUpdate builds a plan update. entries is never serialised as
// null: `entries` is required and a JS client iterates it directly.
func NewPlanUpdate(entries []PlanEntry) PlanUpdate {
	if entries == nil {
		entries = []PlanEntry{}
	}
	return PlanUpdate{SessionUpdate: "plan", Entries: entries}
}

// AvailableCommand is one advertised slash command (schema
// AvailableCommand). The client invokes it by sending "/<name> <input>"
// as ordinary prompt text — the agent owns the parse.
type AvailableCommand struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Input       *AvailableCommandInput `json:"input,omitempty"`
}

// AvailableCommandInput is the unstructured input variant: everything
// typed after the command name. Hint is shown while it is still empty.
type AvailableCommandInput struct {
	Hint string `json:"hint"`
}

// AvailableCommandsUpdate is the `available_commands_update` variant.
// AvailableCommands is required and never null — an EMPTY list is a
// meaningful answer ("this agent has no commands"; Paseo settles its
// command picker on it instead of waiting out a quiet window).
type AvailableCommandsUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"` // always "available_commands_update"
	AvailableCommands []AvailableCommand `json:"availableCommands"`
}

// NewAvailableCommandsUpdate builds the inventory update ([] not null).
func NewAvailableCommandsUpdate(cmds []AvailableCommand) AvailableCommandsUpdate {
	if cmds == nil {
		cmds = []AvailableCommand{}
	}
	return AvailableCommandsUpdate{SessionUpdate: "available_commands_update", AvailableCommands: cmds}
}

// SessionInfoUpdate is the `session_info_update` variant carrying the
// session title. Every schema field is optional (partial update); seek
// only ever sends title, and only a non-empty one (a null title would
// CLEAR the client's label, which seek never means to do).
type SessionInfoUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // always "session_info_update"
	Title         string `json:"title"`
}

// NewSessionInfoUpdate builds a title-only session_info_update.
func NewSessionInfoUpdate(title string) SessionInfoUpdate {
	return SessionInfoUpdate{SessionUpdate: "session_info_update", Title: title}
}

// SessionStarter is the OPTIONAL backend hook the transport calls right
// AFTER a successful session/new or session/load response is written.
// It exists for notifications that describe a session the client must
// already know — available_commands_update chiefly: the schema has the
// agent advertise commands once the session exists, and clients that
// drop updates for unknown session ids would lose a pre-response send.
// Optional sibling (AGENTS.md): fakes without it keep compiling and
// their wire stays byte-identical.
type SessionStarter interface {
	SessionStarted(sessionID string, send func(SessionUpdate))
}
