package main

// ask_user and propose are mounted only where a human can answer (TUI, ACP);
// the choice is made once before registration, so the schema bytes stay stable
// (prefix cache).

// acpLane and autopilotLane/goalMode are passed in rather than re-derived here
// so the caller keeps the single source of truth for lane detection (main.go
// resolves all three once, before this point).
func mountsAskTools(jsonOut bool, prompt, benchmarkTask string, rpcMode, dreamFlag, acpLane, autopilotLane, goalMode bool) bool {
	if acpLane {
		// The client may render a form; acp_askuser.go decides at
		// initialize and leaves the tools answering ErrDisabled on a
		// client that cannot.
		return true
	}
	if autopilotLane || goalMode {
		// Unattended loops: no human for the whole run, and the picker
		// tools would ride every request just to answer ErrDisabled.
		return false
	}
	return willUseTUI(jsonOut, prompt, benchmarkTask, rpcMode, dreamFlag)
}
