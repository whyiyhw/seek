package main

import (
	"fmt"
	"runtime"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
	"github.com/whyiyhw/seek/internal/tools/bash"
)

// sandboxLaneUnavailable is the failIfUnavailable refusal (card c_5hdekz).
// The point is not the wording but the contract: the user asked for a
// boundary and this host has none, so starting anyway would run exactly the
// commands they meant to confine with no jail at all — silently. Claude
// Code's sandbox setting carries the same semantics, for the same reason: a
// security switch that can silently no-op is worse than no switch, because
// the user stops checking by hand.
func sandboxLaneUnavailable() error {
	return fmt.Errorf("config `sandbox.enabled` is on, but this host has no OS sandbox backend "+
		"(runtime %s): Windows/BSD have none, Linux needs Landlock ABI >= 1 (kernel >= 5.13, not disabled), "+
		"macOS needs /usr/bin/sandbox-exec. seek refuses to start rather than run the yolo lane unconfined — "+
		"remove `sandbox.enabled` or run on a supported host", runtime.GOOS)
}

// resolveSandboxGate turns the `sandbox` config section into the bash tool's
// exec-time confinement resolver. Same division of labour as
// resolveGuardPolicy (c_wi7hzl): the posture lives in the subsystem, the
// file format lives in internal/config, and cmd/seek only translates.
//
// Returns (nil, nil) when the section is absent or disabled — the shipped
// posture, i.e. byte-for-byte the behaviour every existing config already
// has. Returns an error when it is enabled on a host with no backend: the
// failIfUnavailable contract, resolved ONCE at startup so a session can
// never begin under a promise the kernel cannot keep. `avail` is the
// platform probe (sandbox.Available() in production) passed in rather than
// called here so the refusal path is testable on a host that HAS a backend.
//
// The gate reads the LIVE preference and cwd per call — /yolo, the ACP
// lane's Reanchor and the unattended lanes' own elevation all move those
// after this function returns.
func resolveSandboxGate(cfg config.Config, policy *permission.Policy, avail bool) (func() *sandbox.Options, error) {
	if !cfg.SandboxEnabled() {
		return nil, nil
	}
	if !avail {
		return nil, sandboxLaneUnavailable()
	}
	return bash.YoloSandboxGate(policy), nil
}
