//go:build !linux

package sandbox

// RunTrampolineIfRequested is a no-op on platforms without a re-exec
// trampoline. main() calls this unconditionally on every platform.
func RunTrampolineIfRequested() {}
