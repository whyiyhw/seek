package routines

// Env carries these because flag.Parse stops at "autopilot". An unattended run
// must not use a metered key unless EnvAutopilotAllowMetered names the
// approver (docs/pitfalls/typed-agents-orchestration/).
const (
	// EnvAutopilotCron marks a cron-fired `seek autopilot run` child.
	EnvAutopilotCron = "SEEK_AUTOPILOT_CRON"
	// EnvAutopilotProvider pins the lane (default: opencode subscription).
	EnvAutopilotProvider = "SEEK_AUTOPILOT_PROVIDER"
	// EnvAutopilotModel pins the model id (default: the lane's default).
	EnvAutopilotModel = "SEEK_AUTOPILOT_MODEL"
	// EnvAutopilotAllowMetered must name the approver before a
	// cron-fired autopilot run may use a metered (pay-per-token) lane.
	EnvAutopilotAllowMetered = "SEEK_AUTOPILOT_ALLOW_METERED"
)
