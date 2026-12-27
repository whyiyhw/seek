package autopilot

import (
	"fmt"
	"regexp"
	"strings"
)

// The lane label goes into the refusal: whether a human is present depends on
// the lane, and a false "unattended" claim taught the model to route around
// the guard.
const (
	LaneAutopilot = "autopilot" // seek autopilot run
	LaneGoal      = "goal"      // seek goal "<goal>"
	LaneACP       = "acp"       // seek acp with SEEK_ACP_YOLO=1
)

// LaneGuardDefault is the compiled posture: off for acp (a human is there to
// ask), on for goal, autopilot and any unknown lane (fail closed).
func LaneGuardDefault(lane string) bool {
	switch lane {
	case LaneACP:
		return false
	case LaneGoal, LaneAutopilot:
		return true
	}
	return true
}

// GuardPattern is a user-appended pattern; a bad regexp is skipped, never
// fatal.
type GuardPattern struct {
	Pattern string
	Refusal string
}

// GuardConfig is the guard's configuration as plain data: Lanes overrides
// (missing = default), Append (additive only) and Env, which beats Lanes.
type GuardConfig struct {
	Lanes  map[string]bool
	Append []GuardPattern
	Env    string
}

// GuardEnvVar is the one-launch override. Format: comma-separated
// `<lane>=<on|off>` pairs, e.g. "acp=on,autopilot=off". Values accept the same
// truthiness sets as the rest of seek's env knobs (on/true/yes/1 and
// off/false/no/0, case-insensitive).
const GuardEnvVar = "SEEK_REMOTE_GUARD"

// GuardPolicy is the resolved guard. The zero value is the shipped posture, so
// it never fails open.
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

// IsRemoteMutating reports whether a command pushes or creates/merges PRs or
// releases. Best-effort string matching, not a security boundary.
func IsRemoteMutating(command string) (bool, string) {
	return GuardPolicy{}.Check(LaneAutopilot, command)
}

// IsRemoteMutatingOnLane names the lane and applies its compiled posture. The
// reason must not claim whether a human is present.
func IsRemoteMutatingOnLane(lane, command string) (bool, string) {
	return GuardPolicy{}.Check(lane, command)
}

// The sandbox clause is hedged: the guard cannot see whether the OS sandbox is
// enabled.
const reasonFormat = "no-remote guard on the %s lane: this lane %s. " +
	"The guard is best-effort string matching, not a security boundary — where the OS sandbox is available it is the real guarantee. " +
	"If the user explicitly asked for this operation in this session, it is theirs to run — in their terminal, or via a shell script they run — not something to route around."

// defaultPatterns is the baseline; config can append but never remove.
var defaultPatterns = []compiledPattern{
	{regexp.MustCompile(`\bgit\s+push\b`), "does not push — local commits are left for review"},
	{regexp.MustCompile(`\bgit\s+remote\s+(add|set-url|rename|remove|set-head)\b`), "does not change git remotes"},
	{regexp.MustCompile(`\bgh\s+(pr|repo|release)\s+(create|merge|close|edit|delete|ready)\b`), "does not open/merge/close PRs or change repos — local commits are left for review"},
	{regexp.MustCompile(`\bgh\s+api\b`), "does not call the GitHub API"},
}
