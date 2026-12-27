package bash

import (
	"os"
	"testing"

	"github.com/whyiyhw/seek/internal/sandbox"
)

// Without this hook the Linux sandbox re-exec of bash.test fails closed, as
// sandbox.Argv refuses in a non-host binary.
func TestMain(m *testing.M) {
	sandbox.RunTrampolineIfRequested()
	os.Exit(m.Run())
}
