//go:build !darwin && !linux

package sandbox

func Available() bool { return false }

// Argv returns name+args unchanged (no sandbox on this platform).
func Argv(opt Options, name string, args ...string) (string, []string) {
	return name, args
}
