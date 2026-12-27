// Package sandbox provides an OS-level filesystem/network jail for seek's
// dangerous subprocesses (v7 柱 O).
//
// It confines file writes, not reads or exec. Per platform:
//   - macOS: seatbelt via sandbox-exec, which also confines network.
//   - Linux: landlock (filesystem only — landlock can't restrict
//     network), applied by a self re-exec trampoline; the host binary's
//     main (or TestMain) must call RunTrampolineIfRequested first.
//   - Windows / others: unsupported, Available() == false.
//
// Use Available() to decide whether to rely on confinement; a caller that
// skips the check must not assume it.
package sandbox

// WritableDirs are the only absolute directories writes are permitted to (plus
// the system temp dir); every other write is denied. AllowNetwork gates
// outbound network.
type Options struct {
	WritableDirs []string
	AllowNetwork bool
}
