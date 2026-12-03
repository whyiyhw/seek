package autopilot

import (
	"fmt"
	"regexp"
	"strings"
)

// Lanes that mount the no-remote guard. The label rides the refusal
// reason because the fact "nobody is watching" belongs to the LANE, not
// to this package: under SEEK_ACP_YOLO a human is present and may have
// asked for the push themselves — the original wording claimed
// "autopilot runs unattended" there, which was false and taught the
// model to route around the guard (c_ajza7r, 2026-11-19).
const (
	LaneAutopilot = "autopilot" // seek autopilot run
	LaneGoal      = "goal"      // seek goal "<goal>"
	LaneACP       = "acp"       // seek acp with SEEK_ACP_YOLO=1
)

// LaneGuardDefault is the COMPILED posture per lane — the answer when
// neither the config file nor the env says otherwise. The distinction
// is the whole point of c_wi7hzl: "is a human in the loop?" is a
// property of the lane, and the two populations answer it differently.
//
//   - acp: a human is AT the editor (Zed, paseo). A push is often the
//     user's next explicit instruction, and refusing it made the model
//     route around the guard (2026-11-19 incident, then again as
//     c_wi7hzl). Default OFF — the lane keeps its own approval story:
//     non-yolo ACP asks per action over session/request_permission, and
//     yolo ACP is an explicit trusted-local opt-in.
//   - goal / autopilot: nobody is there to answer an ask. Default ON —
//     those runs produce LOCAL commits for the morning review
//     (PRD §4 D2).
//   - any other lane: ON (fail closed — a lane this package has never
//     heard of must not silently inherit the loosest posture).
func LaneGuardDefault(lane string) bool {
	switch lane {
	case LaneACP:
		return false
	case LaneGoal, LaneAutopilot:
		return true
	}
	return true
}

// GuardPattern is one user-appended pattern (the `remote_guard.append`
// section of ~/.seek/config.json): a regexp plus the clause the refusal
// reads out. Pattern is compiled by ResolveGuardPolicy; a bad regexp is
// reported and skipped, never fatal (a hand-edited config must not
// brick bash).
type GuardPattern struct {
	Pattern string
	Refusal string
}

// GuardConfig is everything ~/.seek/config.json (plus its env override)
// says about the guard, translated into plain data by cmd/seek so this
// package never imports internal/config — lanes and patterns stay
// here, file-format shapes stay there.
//
//   - Lanes: explicit per-lane overrides. nil map (or a missing key) =
//     LaneGuardDefault. Present key wins.
//   - Append: extra patterns. Additive only — the compiled default set
//     cannot be removed from the file, so "the guard stopped blocking
//     git push" always means a lane switch, never a truncated table.
//   - Env: the raw SEEK_REMOTE_GUARD value (empty = unset). Beats Lanes
//     for one launch, same precedence shape as SEEK_AUTO_COMPACT —
//     CI / one-off runs inject it without touching the user's file.
type GuardConfig struct {
	Lanes  map[string]bool
	Append []GuardPattern
	Env    string
}

// GuardEnvVar is the one-launch override. Format: comma-separated
// `<lane>=<on|off>` pairs, e.g. "acp=on,autopilot=off". Values accept
// the same truthiness sets as the rest of seek's env knobs
// (on/true/yes/1 and off/false/no/0, case-insensitive). Any other token
// is ignored (the file's setting stands) rather than guessed at — a
// typo must not silently flip a lane's posture.
const GuardEnvVar = "SEEK_REMOTE_GUARD"

// GuardPolicy is the resolved guard: per-lane enablement plus the
// pattern set (compiled defaults followed by user appends). The ZERO
// VALUE is the shipped posture (no overrides, no appends) — so
// `GuardPolicy{}` can never fail open.
type GuardPolicy struct {
	lanes    map[string]bool
	patterns []compiledPattern
}

type compiledPattern struct {
	re      *regexp.Regexp
	refusal string
}

// ResolveGuardPolicy merges the three sources, lowest first: compiled
// lane defaults < config file < SEEK_REMOTE_GUARD. It returns the
// policy plus non-fatal warnings (bad append regexps, unparsable env
// tokens) for the caller to print to stderr — startup must not die on a
// hand-edited config.
func ResolveGuardPolicy(cfg GuardConfig) (GuardPolicy, []error) {
	var warns []error
	p := GuardPolicy{}
	if len(cfg.Lanes) > 0 {
		p.lanes = make(map[string]bool, len(cfg.Lanes))
		for lane, on := range cfg.Lanes {
			lane = strings.ToLower(strings.TrimSpace(lane))
			if lane == "" {
				warns = append(warns, fmt.Errorf("remote_guard.lanes: empty lane name ignored"))
				continue
			}
			p.lanes[lane] = on
		}
	}
	for lane, on := range parseGuardEnv(cfg.Env, &warns) {
		if p.lanes == nil {
			p.lanes = map[string]bool{}
		}
		p.lanes[lane] = on
	}
	p.patterns = append(p.patterns, defaultPatterns...)
	for _, ap := range cfg.Append {
		re, err := regexp.Compile(ap.Pattern)
		if err != nil {
			warns = append(warns, fmt.Errorf("remote_guard.append[%q]: %v", ap.Pattern, err))
			continue
		}
		refusal := strings.TrimSpace(ap.Refusal)
		if refusal == "" {
			refusal = "does not perform an operation matched by remote_guard.append"
		}
		p.patterns = append(p.patterns, compiledPattern{re: re, refusal: refusal})
	}
	return p, warns
}

// parseGuardEnv reads SEEK_REMOTE_GUARD. Empty = no opinion (the file
// stands). Unparsable pairs become warnings, never a guess.
func parseGuardEnv(raw string, warns *[]error) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.Split(raw, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		lane, val, ok := strings.Cut(tok, "=")
		lane = strings.ToLower(strings.TrimSpace(lane))
		if !ok || lane == "" {
			*warns = append(*warns, fmt.Errorf("%s: ignoring %q (want <lane>=<on|off>)", GuardEnvVar, tok))
			continue
		}
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "1", "true", "yes", "on":
			out[lane] = true
		case "0", "false", "no", "off":
			out[lane] = false
		default:
			*warns = append(*warns, fmt.Errorf("%s: ignoring %q (want <lane>=<on|off>)", GuardEnvVar, tok))
		}
	}
	return out
}

// Enabled reports whether this policy mounts the guard on lane. The
// zero value answers with LaneGuardDefault, so a caller that never
// touched config keeps the shipped posture.
func (p GuardPolicy) Enabled(lane string) bool {
	if lane == "" {
		lane = LaneAutopilot
	}
	if v, ok := p.lanes[lane]; ok {
		return v
	}
	return LaneGuardDefault(lane)
}

// Check is the guard itself: does command perform a remote mutation on
// this lane? A lane whose guard is disabled never matches — that is the
// configuration surface doing its job, not a narrower pattern set.
func (p GuardPolicy) Check(lane, command string) (bool, string) {
	if lane == "" {
		lane = LaneAutopilot // the historical home of the lane-less entry point
	}
	if !p.Enabled(lane) {
		return false, ""
	}
	patterns := p.patterns
	if len(patterns) == 0 {
		patterns = defaultPatterns
	}
	for _, pt := range patterns {
		if pt.re.MatchString(command) {
			return true, fmt.Sprintf(reasonFormat, lane, pt.refusal)
		}
	}
	return false, ""
}

// IsRemoteMutating reports whether a shell command performs a REMOTE
// mutation — pushing commits or creating/merging PRs/releases. Autopilot
// subagents run unattended and must NOT reach the remote (PRD §4 D2):
// they produce LOCAL commits for the user to review in the morning.
//
// This is the policy half of the no-remote guard; bash.Tool.WithDeny is
// the mechanism. It is best-effort string matching (defense-in-depth, not
// a security boundary — 柱 O's OS sandbox is the kernel-level guarantee).
// Read-only network ops (git fetch / pull, gh pr view) are allowed.
//
// Lane-less entry point, kept for the existing callers and tests: the
// reason reports the autopilot lane and the COMPILED posture. Live mount
// points build a GuardPolicy from config and call GuardPolicy.Check, so
// the refusal cannot assert a lane it is not on.
func IsRemoteMutating(command string) (bool, string) {
	return GuardPolicy{}.Check(LaneAutopilot, command)
}

// IsRemoteMutatingOnLane is IsRemoteMutating with the calling lane named
// in the reason AND the lane's compiled posture applied (c_wi7hzl: on
// the acp lane that means "not blocked by default"). The reason is
// disposition guidance, not a fact claim: it says what the guard is
// (best-effort matching), where it is mounted (the named lane), and what
// a human-authorised session should do instead of engineering a bypass.
// The guard cannot know whether a human is present or has authorised the
// operation; it must not say.
func IsRemoteMutatingOnLane(lane, command string) (bool, string) {
	return GuardPolicy{}.Check(lane, command)
}

// reasonFormat composes a refusal from the lane and the pattern's clause.
// The sandbox clause is deliberately hedged: the OS sandbox is only the
// real guarantee where it is actually available/enabled, and the guard
// must not assert an enforcement fact it cannot see (the same mistake as
// the old "runs unattended" text, c_ajza7r).
const reasonFormat = "no-remote guard on the %s lane: this lane %s. " +
	"The guard is best-effort string matching, not a security boundary — where the OS sandbox is available it is the real guarantee. " +
	"If the user explicitly asked for this operation in this session, it is theirs to run — in their terminal, or via a shell script they run — not something to route around."

// defaultPatterns is the compiled baseline table. It is ADDITIVE with
// config: users can append patterns, never remove these (removing
// `git push` protection is a LANE switch — remote_guard.lanes.<lane>
// — which keeps the reason copy honest about why nothing fired).
var defaultPatterns = []compiledPattern{
	{regexp.MustCompile(`\bgit\s+push\b`), "does not push — local commits are left for review"},
	{regexp.MustCompile(`\bgit\s+remote\s+(add|set-url|rename|remove|set-head)\b`), "does not change git remotes"},
	{regexp.MustCompile(`\bgh\s+(pr|repo|release)\s+(create|merge|close|edit|delete|ready)\b`), "does not open/merge/close PRs or change repos — local commits are left for review"},
	{regexp.MustCompile(`\bgh\s+api\b`), "does not call the GitHub API"},
}
