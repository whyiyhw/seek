// Wire types and outcome decoding for session/request_permission. The legacy
// bare-string outcome is still accepted on decode for older clients.
package acp

import (
	"encoding/json"
)

// MethodRequestPermission is the wire method for a client-side approval
// prompt.
const MethodRequestPermission = "session/request_permission"

// Permission option kinds, per the schema's PermissionOptionKind.
const (
	OptionAllowOnce    = "allow_once"
	OptionAllowAlways  = "allow_always"
	OptionRejectOnce   = "reject_once"
	OptionRejectAlways = "reject_always"
)

// RequestPermissionParams is session/request_permission's params; Options must
// have at least one entry.
type RequestPermissionParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  PermissionToolCall `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
}

// PermissionToolCall is the toolCall subject (schema: ToolCallUpdate
// subset — toolCallId is the only required field). The id is minted by
// the asker ("perm-<n>"), not a real tool call id: the permission gate
// fires before a tool-call id exists on the ACP side, and the schema
// only requires the field to be present and unique.
type PermissionToolCall struct {
	ToolCallID string                `json:"toolCallId"`
	Kind       string                `json:"kind,omitempty"` // "execute"|"edit"|"read"|"other"
	Title      string                `json:"title,omitempty"`
	Content    []ToolCallContentWrap `json:"content,omitempty"`
}

// ToolCallContentWrap is one entry of toolCall.content (schema:
// ToolCallContent's "content" variant — a wrapper around a Content
// block; seek sends text blocks with the command / path / diff).
type ToolCallContentWrap struct {
	Type    string       `json:"type"` // "content"
	Content ContentBlock `json:"content"`
}

// PermissionOption is one selectable answer (schema: PermissionOption).
// OptionId is what the client echoes back in the selected outcome; Kind
// is the UI hint (allow_once/allow_always/reject_once/…).
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// PermissionOptions is the standard four-way menu seek offers.
func PermissionOptions() []PermissionOption {
	return []PermissionOption{
		{OptionID: OptionAllowOnce, Name: "Allow", Kind: OptionAllowOnce},
		{OptionID: OptionAllowAlways, Name: "Always allow", Kind: OptionAllowAlways},
		{OptionID: OptionRejectOnce, Name: "Reject", Kind: OptionRejectOnce},
		{OptionID: OptionRejectAlways, Name: "Always reject", Kind: OptionRejectAlways},
	}
}

// PermissionDecision is the decoded answer to one permission request;
// Cancelled covers every no-answer ending.
type PermissionDecision int

const (
	DecisionAllowOnce PermissionDecision = iota
	DecisionAllowAlways
	DecisionReject
	DecisionCancelled
	DecisionRejectAlways
)

// ParsePermissionOutcome decodes a session/request_permission reply; an
// optionId outside the offered four is a rejection.
func ParsePermissionOutcome(raw []byte) PermissionDecision {
	var body struct {
		Outcome json.RawMessage `json:"outcome"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || len(body.Outcome) == 0 {
		return DecisionCancelled
	}
	// Nested-object form first (current schema): {"outcome":…,"optionId":…}.
	var nested struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"optionId"`
	}
	if err := json.Unmarshal(body.Outcome, &nested); err == nil && nested.Outcome != "" {
		switch nested.Outcome {
		case "cancelled":
			return DecisionCancelled
		case "selected":
			return classifyOptionID(nested.OptionID)
		}
	}
	// Legacy bare-string form: {"outcome":"allow_once"}.
	var legacy string
	if err := json.Unmarshal(body.Outcome, &legacy); err == nil && legacy != "" {
		return classifyOptionID(legacy)
	}
	return DecisionCancelled
}

func classifyOptionID(id string) PermissionDecision {
	switch id {
	case OptionAllowOnce:
		return DecisionAllowOnce
	case OptionAllowAlways:
		return DecisionAllowAlways
	case OptionRejectOnce:
		return DecisionReject
	case OptionRejectAlways:
		return DecisionRejectAlways
	default:
		return DecisionReject // unknown echo: deny
	}
}

// ParsePermissionSelection returns the raw optionId unclassified, for the
// ask_user fallback where ids are the question's own; ok=false means no usable
// selection.
func ParsePermissionSelection(raw []byte) (optionID string, ok bool) {
	var body struct {
		Outcome json.RawMessage `json:"outcome"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || len(body.Outcome) == 0 {
		return "", false
	}
	var nested struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"optionId"`
	}
	if err := json.Unmarshal(body.Outcome, &nested); err == nil && nested.Outcome != "" {
		if nested.Outcome != "selected" || nested.OptionID == "" {
			return "", false
		}
		return nested.OptionID, true
	}
	// Legacy bare-string form: the string IS the option id.
	var legacy string
	if err := json.Unmarshal(body.Outcome, &legacy); err == nil && legacy != "" {
		return legacy, true
	}
	return "", false
}
