package main

// asktools_lane.go decides whether this process's tool registry carries
// the two tools that exist ONLY to ask a human through a structured
// picker: `ask_user` and `propose`.
//
// Why the mount set (not the policy mode) is the lever (card c_agq2v4):
// askPolicy is born ModeDisabled and a headless lane keeps it there, so a
// model that CALLS ask_user/propose gets ErrDisabled back ("rephrase as a
// question") — a wasted turn plus the dead schema bytes on every request.
// The 2026-12-09 OpenDesign three-arm ablation (c_bf4q4x) put a number on
// that: the slim arm (full registry minus ask_user/propose/references/
// schedule_wakeup, everything riding the headless print lane) passed
// 55/60 vs full's 51/60 at 85% of the median cost. Removing the two
// tools from lanes that cannot answer them is therefore not a
// availability trade — it is strictly fewer bytes and fewer dead turns.
//
// What must NOT change:
//
//   - TUI: it renders the picker; both tools ride along exactly as before.
//   - ACP: a session always has a human, and acp_askuser.go arms the
//     policy at initialize when (and only when) the client can render a
//     form. The mount decision is made BEFORE the handshake, so ACP
//     mounts both unconditionally and the ErrDisabled answer stays the
//     honest one for a client that cannot show a form.
//
// Everything else is headless: print (-p), json, piped stdin, rpc,
// benchmark, dream, and the two unattended orchestration lanes
// (autopilot, goal). Those lose both tools.
//
// The registry freezes on the first Wire(); the decision is taken once,
// before registration, so the schema bytes of a mounted set stay
// package-level constants and the request prefix is stable for the
// session's life (prefix-cache discipline — see AGENTS.md).

// mountsAskTools reports whether this process's registry should carry
// ask_user + propose. Inputs mirror willUseTUI's (the single TUI oracle)
// plus the lanes willUseTUI cannot see: the ACP positional subcommand and
// the two flag.Args()-derived orchestration subcommands.
//
// acpLane and autopilotLane/goalMode are passed in rather than re-derived
// here so the caller keeps the single source of truth for lane detection
// (main.go resolves all three once, before this point).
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
