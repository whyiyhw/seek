package compact

import (
	"testing"

	"github.com/whyiyhw/seek/pkg/agent"
)

// The bootstrap turn is machine-written; session readers recognize it by
// this opening (pkg/agent/machineuser.go). Rewording it fails here.
func TestBootstrap_RecognizedAsMachineUserMessage(t *testing.T) {
	if k := agent.MachineUserKind(Bootstrap("we fixed X")[0]); k != agent.MachineCompact {
		t.Fatalf("bootstrap user turn kind = %q, want %q", k, agent.MachineCompact)
	}
}
