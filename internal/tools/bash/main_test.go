package bash

import (
	"os"
	"testing"

	"github.com/whyiyhw/seek/internal/sandbox"
)

// TestMain makes this test binary a sandbox trampoline host, exactly as
// cmd/seek's main() is: on Linux, WithSandbox re-execs os.Executable()
// (here bash.test) to apply Landlock, and without this hook that re-exec
// would refuse (sandbox.Argv fails closed in a non-host binary).
func TestMain(m *testing.M) {
	sandbox.RunTrampolineIfRequested()
	os.Exit(m.Run())
}
