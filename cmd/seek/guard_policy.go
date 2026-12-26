package main

import (
	"os"

	"github.com/whyiyhw/seek/internal/autopilot"
	"github.com/whyiyhw/seek/internal/config"
)

// resolveGuardPolicy translates the config file's plain-data
// `remote_guard` section (plus $SEEK_REMOTE_GUARD) into the autopilot
// package's guard policy. The two structs are separate on purpose: the
// lane labels and pattern set are internal/autopilot's jurisdiction,
// while the on-disk field names are internal/config's — neither package
// imports the other (card c_wi7hzl).
//
// Warnings (a bad append regexp, a garbled env token) are returned, not
// fatal: a hand-edited config must degrade to the compiled posture,
// never brick startup or bash.
func resolveGuardPolicy(cfg config.Config) (autopilot.GuardPolicy, []error) {
	gc := autopilot.GuardConfig{Env: os.Getenv(autopilot.GuardEnvVar)}
	if cfg.RemoteGuard != nil {
		gc.Lanes = cfg.RemoteGuard.Lanes
		for _, p := range cfg.RemoteGuard.Append {
			gc.Append = append(gc.Append, autopilot.GuardPattern{Pattern: p.Pattern, Refusal: p.Refusal})
		}
	}
	return autopilot.ResolveGuardPolicy(gc)
}

// remoteGuardLane names the lane this process runs on for the no-remote
// guard, "" when the lane never mounts one. The inputs are mutually
// exclusive today; the order makes the precedence explicit.
func remoteGuardLane(acpYolo, autopilotLane, goalMode bool) string {
	switch {
	case acpYolo:
		return autopilot.LaneACP
	case autopilotLane:
		return autopilot.LaneAutopilot
	case goalMode:
		return autopilot.LaneGoal
	}
	return ""
}

// guardFor mounts the no-remote guard on a lane that the resolved
// policy leaves ENABLED. Returns nil for an empty lane (no guard was
// ever mounted there — every caller outside the three unattended lanes
// passes "" ) and for a disabled lane, so callers can use the "nil = no
// guard" contract of bash.Tool.WithDeny / the subagent runner's
// bashGuard.
func guardFor(p autopilot.GuardPolicy, lane string) func(string) (bool, string) {
	if lane == "" || !p.Enabled(lane) {
		return nil
	}
	return func(command string) (bool, string) {
		return p.Check(lane, command)
	}
}
