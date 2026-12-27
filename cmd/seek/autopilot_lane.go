package main

import (
	"fmt"
	"strings"

	"github.com/whyiyhw/seek/internal/permission"
)

// args is what flag.Parse left behind, not os.Args: `seek --yolo autopilot run`
// must be recognised too. flag.Parse stops at the positional, so a flag after it
// would silently become part of the goal; that is refused, but only for flags this
// binary registers, because a goal may mention "--foo".
func autopilotInvocation(args []string, lookup func(string) bool) (bool, string, error) {
	if len(args) == 0 || args[0] != "autopilot" {
		return false, "", nil
	}
	if len(args) < 2 || args[1] != "run" {
		// Not an error: `seek autopilot` alone reaches runAutopilot and
		// gets its usage line, same as before this change. A different
		// verb (`autopilot plan`) has no lane today either.
		return true, "", nil
	}
	rest := args[2:]
	for _, tok := range rest {
		if !misplacedFlag(tok, lookup) {
			continue
		}
		return true, "", fmt.Errorf(
			"seek autopilot run: %q is a flag, but flag parsing stops at the `autopilot` subcommand — put it BEFORE the subcommand: `seek %s autopilot run \"<goal>\"`", tok, tok)
	}
	return true, strings.TrimSpace(strings.Join(rest, " ")), nil
}

// misplacedFlag reports whether tok is a flag THIS binary registers:
// "--name" / "--name=value" / "-name" / "-name=value" whose name is in
// the flag set. An unknown dash-token stays prose.
func misplacedFlag(tok string, lookup func(string) bool) bool {
	if lookup == nil || !strings.HasPrefix(tok, "-") {
		return false
	}
	name := strings.TrimPrefix(strings.TrimPrefix(tok, "-"), "-")
	if i := strings.Index(name, "="); i >= 0 {
		name = name[:i]
	}
	if name == "" {
		return false // bare "-" / "--" (the latter is flag.Parse's own terminator)
	}
	return lookup(name)
}

// prefInputs is the whole decision surface for the startup permission
// preference — every axis that can move it, in one value, so the
// precedence is testable without booting the CLI.
type prefInputs struct {
	flagYolo      bool // --yolo
	acpYolo       bool // SEEK_ACP_YOLO, already gated on the acp lane
	acpLane       bool
	approvalStdin bool // --approval-stdin AND --json (already conjoined)
	autopilotLane bool // `seek autopilot run …`
}

// initialPreference resolves the startup preference. Precedence is Yolo > Ask
// > Deny:
//
//   - Yolo: --yolo, SEEK_ACP_YOLO on the acp lane, or the autopilot lane
//     (nobody is present to answer an ask). The no-remote bash guard,
//     not the preference, is what keeps an unattended run from pushing.
//   - Ask: the JSONL print lane with --approval-stdin (its prompts are
//     answerable over stdin) or a non-yolo acp session (its askFn turns
//     every request into session/request_permission, and every
//     no-answer ending denies — so Ask is never a loosening).
//   - Deny: everything else, including plain `-p`.
func initialPreference(in prefInputs) permission.Preference {
	switch {
	case in.flagYolo || in.acpYolo || in.autopilotLane:
		return permission.PrefYolo
	case in.approvalStdin || in.acpLane:
		return permission.PrefAsk
	default:
		return permission.PrefDeny
	}
}
