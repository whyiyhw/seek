// hint.go — context-aware error annotations for bash commands denied in
// plan-analyze, plus the success-path advisory trailer.
//
// The permission package returns a vanilla ErrDenied; bash.Execute wraps it
// with this hint at the tool boundary.

package bash

import "strings"

// planAnalyzeBashHint returns a context-aware suggestion for why a bash
// command was denied in plan-analyze and what to try instead.
func planAnalyzeBashHint(command string, askTools bool) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)

	var hints []string

	if hintCDPrefix(lower) {
		hints = append(hints, "drop the `cd` prefix — seek's bash tool already runs from the project root")
	}
	if hintGitViaBash(trimmed) {
		hints = append(hints, "use the `git` tool (subcommand-whitelisted, plan-mode allowed) instead of `bash(\"git …\")`")
	}
	if hintGoTest(lower) {
		hints = append(hints, "for verification use `go vet ./...` or `go build -n ./...` (whitelisted); `go test` runs code and is denied because it has side effects")
	}
	if hasShellMetachars(trimmed) {
		hints = append(hints, "remove shell metacharacters (`;`, `&&`, `|`, `>`, `` ` ``, `$(`) — chaining / redirect / substitution is never allowed in plan-analyze regardless of the rest of the command")
	}

	if len(hints) == 0 {
		// (1) propose: stay in plan-mode, add the work as a plan
		//     step, then execute it in plan-execute where bash is
		//     allowed (per-call y/N). ONLY on a lane that mounts the
		//     tool — a headless lane's registry has neither propose
		//     nor ask_user, so naming it would send the model at an
		//     "unknown tool" wall (card c_agq2v4: the lean print lane
		//     drops both).
		// (2) mode switch: ask user to press Shift+Tab (cycles
		//     mode) or type /yolo (in-session toggle). Both keep
		//     the session, neither requires a restart.
		// (3) read alternative: maybe this question can be answered
		//     by reading files directly (the whitelisted inspector
		//     hint).
		//
		// Crucially, do NOT suggest --yolo flag restart. That loses session
		// state.
		if !askTools {
			return "no whitelist match. If you genuinely need this command: (1) ask the user to press Shift+Tab to switch modes (cycles Ask → Plan → Yolo) or type /yolo to allow writes in-session — both keep your session intact, no restart needed; or (2) if the question can be answered by reading source, use read/grep/list_dir/git tool or a whitelisted inspector (go vet, go list, go doc, …) — this lane has no approval picker, so state in your reply what you need, what you would run, and why. NEVER suggest restarting with --yolo flag — that destroys session state and the user can switch modes without it."
		}
		return "no whitelist match. If you genuinely need this command: (1) call propose() with this work as a step — it will run in plan-execute where bash is allowed (per-call y/N); or (2) ask the user to press Shift+Tab to switch modes (cycles Ask → Plan → Yolo) or type /yolo to allow writes in-session — both keep your session intact, no restart needed; or (3) if the question can be answered by reading source, use read/grep/list_dir/git tool or a whitelisted inspector (go vet, go list, go doc, …). NEVER suggest restarting with --yolo flag — that destroys session state and the user can switch modes without it."
	}
	return strings.Join(hints, "; ")
}

func hintCDPrefix(lower string) bool {
	return strings.HasPrefix(lower, "cd ") || strings.HasPrefix(lower, "cd\t")
}

func hintGitViaBash(cmd string) bool {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return false
	}
	if fields[0] == "git" {
		return true
	}
	for i := 1; i < len(fields); i++ {
		if fields[i] != "git" {
			continue
		}
		switch fields[i-1] {
		case "&&", "||", ";", "|":
			return true
		}
	}
	return false
}

// hintGoTest matches `go test` as a token sequence — anywhere in the
// command, not just at the start. The model often writes `go test
// ./...` or chains it after a cd, and either form hits this branch.
func hintGoTest(lower string) bool {
	fields := strings.Fields(lower)
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == "go" && fields[i+1] == "test" {
			return true
		}
	}
	return false
}

// Each class is text the model sees and pays for on every later request; a
// nudge that does not change behaviour is pure cost.

// Returns a phrase when the command hit one of the two remaining classes AND
// that class has not fired yet in this session; empty otherwise.
//
// limit may be nil (a Tool built without New, e.g. a bare Tool{} in a test):
// the guards still fire, just without the once-per-session cap.
func bashAdvisory(command string, limit *advisoryLimiter) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}

	var advisories []string

	// Pick the "effective" first token — if the command starts with
	// `cd <path> &&`, the meaningful command comes after.
	switch target := firstTokenAfterCD(fields); target {
	case "cat", "head", "tail":
		if limit.allow(advisoryRead) {
			advisories = append(advisories, "for reading file contents use the `read` tool — paginated output with line numbers, no shell quoting needed")
		}
	}

	// Only meaningful when the tool could NOT strip the prefix automatically
	// (Execute strips `cd <session cwd> &&` before running, so the hint is
	// reserved for the cds we deliberately left alone).
	if hintCDPrefix(strings.ToLower(trimmed)) && limit.allow(advisoryCD) {
		advisories = append(advisories, "drop the `cd` prefix — seek's bash tool already runs from the project root")
	}

	if len(advisories) == 0 {
		return ""
	}
	return strings.Join(advisories, "; ")
}

// firstTokenAfterCD returns the meaningful first command token,
// skipping past `cd <path> &&` / `cd <path> ;`. Empty when nothing
// usable.
func firstTokenAfterCD(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	if fields[0] != "cd" {
		return fields[0]
	}
	for i := 1; i < len(fields); i++ {
		switch fields[i] {
		case "&&", "||", ";", "|":
			if i+1 < len(fields) {
				return fields[i+1]
			}
		}
	}
	return ""
}
