package bash

import (
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
)

// YoloSandboxGate returns a WithSandboxGate resolver that confines a
// command IFF the policy's LIVE preference is yolo (card c_5hdekz).
//
// Why a gate and not a static WithSandbox option: yolo is runtime state,
// not a startup flag. `--yolo`, the TUI's /yolo toggle, SEEK_ACP_YOLO and
// the unattended lanes' own elevation all end in Policy.SetPref(PrefYolo),
// and any of them can land after the tool was built (the registry freezes
// at startup). A startup snapshot would either jail every watched session
// too — confining commands a human is right there to approve — or leave a
// session the user just switched loose for the rest of its life. Resolving
// per call makes the jail a property of the posture it claims to describe.
//
// The cwd is read per call as well: the ACP lane re-anchors the policy
// (Policy.Reanchor) at session boundaries, so the writable set has to
// follow the session's project root rather than a captured string. An
// empty cwd means "no project root known yet" — no jail for that call,
// never a jail rooted at "/".
//
// AllowNetwork stays TRUE. This card confines WRITES; the yolo lane was
// never network-restricted (the no-remote guard is about `git push` / PR,
// not sockets), so flipping the config on would otherwise silently remove
// a capability the flip never mentions and break every `go mod download` /
// `git fetch` an unattended worker needs. Confining READS is a separate
// piece of work — SBPL needs a `(deny file-read* …)` family and Landlock
// needs an allow list in place of today's "deny writes everywhere else"
// shape (docs/guide-sandbox.md §5) — so this jar is write-only by design,
// exactly like the autopilot subagent jar it shares.
func YoloSandboxGate(p *permission.Policy) func() *sandbox.Options {
	return func() *sandbox.Options {
		if p == nil || p.Pref() != permission.PrefYolo {
			return nil
		}
		dir := p.CWD()
		if dir == "" {
			return nil
		}
		return &sandbox.Options{WritableDirs: []string{dir}, AllowNetwork: true}
	}
}
