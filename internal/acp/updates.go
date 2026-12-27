package acp

// Wire-only session/update variants (plan, commands, session info), shaped by
// the ACP schema; none of them feeds the model.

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

// AvailableCommandsUpdate is the `available_commands_update` variant; the list
// is never null, and empty is a meaningful answer.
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

// SessionInfoUpdate carries the session title. Send only a non-empty one: a
// null title would clear the client's label.
type SessionInfoUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // always "session_info_update"
	Title         string `json:"title"`
}

// NewSessionInfoUpdate builds a title-only session_info_update.
func NewSessionInfoUpdate(title string) SessionInfoUpdate {
	return SessionInfoUpdate{SessionUpdate: "session_info_update", Title: title}
}

// SessionStarter is an optional hook called after a session/new or
// session/load response is written, since clients drop updates for unknown
// session ids.
type SessionStarter interface {
	SessionStarted(sessionID string, send func(SessionUpdate))
}
