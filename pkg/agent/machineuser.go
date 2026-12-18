package agent

// Machine-written user messages (card c_eegyfs). The recognizer lives in
// the leaf internal/machineuser so storage-side readers (internal/session)
// can use it without importing pkg/agent; these names are kept so writers
// and readers that already speak agent.* are unchanged.

import (
	"github.com/whyiyhw/seek/internal/machineuser"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// MachineKind names which seam wrote a user-role message ("" = human).
type MachineKind = machineuser.Kind

const (
	MachineToolImage  = machineuser.ToolImage
	MachineContinue   = machineuser.Continue
	MachineTruncation = machineuser.Truncation
	MachineGuidance   = machineuser.Guidance
	MachineContext    = machineuser.Context
	MachineCompact    = machineuser.Compact
	// MachineCompactMidTurn: internal/compact.MidTurnContinue.
	MachineCompactMidTurn = machineuser.CompactMidTurn
	MachineGoal           = machineuser.Goal
)

// Writer-side texts pkg/agent appends (see internal/machineuser).
const (
	autoContinueText       = machineuser.AutoContinueText
	truncationNoticePrefix = machineuser.TruncationNoticePrefix
	toolImageMarkerInfix   = machineuser.ToolImageMarkerInfix
)

// MachineUserKind reports which seam wrote m, or "" for the human.
func MachineUserKind(m deepseek.Message) MachineKind { return machineuser.KindOf(m) }

// IsMachineUserMessage reports whether m is a user-role message some seam
// appended, not something the human wrote.
func IsMachineUserMessage(m deepseek.Message) bool { return machineuser.Is(m) }

// IsToolImageMessage reports whether m is read-vision's appended image
// message.
func IsToolImageMessage(m deepseek.Message) bool { return machineuser.IsToolImage(m) }

// ToolImageCallIDs returns the tool call id behind each image of a
// read-vision image message, in Images order (nil for any other message).
func ToolImageCallIDs(m deepseek.Message) []string { return machineuser.ToolImageCallIDs(m) }
