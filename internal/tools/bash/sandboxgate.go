package bash

import (
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
)

// YoloSandboxGate returns a WithSandboxGate resolver that confines a command
// IFF the policy's LIVE preference is yolo.
//
// Why a gate and not a static WithSandbox option: yolo is runtime state, not a
// startup flag. `--yolo`, the TUI's /yolo toggle, SEEK_ACP_YOLO and the
// unattended lanes' own elevation all end in Policy.SetPref(PrefYolo), and any
// of them can land after the tool was built (the registry freezes at startup).
//
// An empty cwd means "no project root known yet" — no jail for that call,
// never a jail rooted at "/".
//
// AllowNetwork stays TRUE. This card confines WRITES; the yolo lane was never
// network-restricted (the no-remote guard is about `git push` / PR, not
// sockets), so flipping the config on would otherwise silently remove a
// capability the flip never mentions and break every `go mod download` / `git
// fetch` an unattended worker needs.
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
