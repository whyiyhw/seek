// elicitation.go holds the wire types for `elicitation/create`, the ACP method
// for asking the human a structured question, gated on
// `clientCapabilities.elicitation.form`.
package acp

import "encoding/json"

// MethodElicitationCreate is the wire method an agent calls to ask the
// client for structured user input (schema: CLIENT_METHODS.elicitation_create
// → "elicitation/create").
const MethodElicitationCreate = "elicitation/create"

// ElicitationModeForm is the only mode seek sends. The schema also has
// "url" (direct the user to a link) — meaningless for a multiple-choice
// question, and a client that only advertises `form` would reject it.
const ElicitationModeForm = "form"

// Elicitation action vocabulary. seek maps decline and cancel identically
// (Cancelled).
const (
	ElicitationAccept  = "accept"
	ElicitationDecline = "decline"
	ElicitationCancel  = "cancel"
)

// ClientCapabilities is the subset of the client's initialize params seek
// reads.
type ClientCapabilities struct {
	Elicitation *ElicitationCapabilities `json:"elicitation,omitempty"`
	// Terminal is the client's terminal-channel advertisement (schema:
	// ClientCapabilities.terminal). Read through SupportsTerminal (the
	// gate), never directly: the _meta switch can revoke it.
	Terminal bool `json:"terminal,omitempty"`
	// Session carries session-scoped capabilities (schema:
	// ClientCapabilities.session → ClientSessionCapabilities). Only the
	// experimental `compaction` member is read (compaction.go).
	Session *ClientSessionCapabilities `json:"session,omitempty"`
	// Meta carries the client's `_meta` object raw; the terminal lane
	// reads the `terminal_output` kill switch out of it (terminal.go).
	Meta map[string]json.RawMessage `json:"_meta,omitempty"`
}

// ClientSessionCapabilities members are objects where presence ({}) means
// supported; null or omitted means not advertised.
type ClientSessionCapabilities struct {
	// Compaction gates the experimental compaction updates; only the object's
	// presence is read.
	Compaction json.RawMessage `json:"compaction,omitempty"`
}

// ElicitationCapabilities mirrors the schema: an OBJECT whose sub-fields
// advertise each mode, where presence ({} on the wire) means supported.
// Null and omitted are equivalent and both mean "not advertised".
type ElicitationCapabilities struct {
	Form *ElicitationFormCapabilities `json:"form,omitempty"`
	URL  *ElicitationURLCapabilities  `json:"url,omitempty"`
}

// ElicitationFormCapabilities is the on-switch for form elicitation. It
// has no fields — supplying `{}` IS the advertisement (schema comment:
// "Supplying {} explicitly advertises form support").
type ElicitationFormCapabilities struct{}

// ElicitationURLCapabilities is the URL-mode on-switch. seek never sends
// url elicitations; the field exists so a decode round-trip keeps what the
// client said.
type ElicitationURLCapabilities struct{}

// SupportsElicitationForm reports whether the client advertised form-based
// elicitation; a request to a client that did not would fail with -32601 or
// hang.
func (c ClientCapabilities) SupportsElicitationForm() bool {
	return c.Elicitation != nil && c.Elicitation.Form != nil
}

// CreateElicitationParams is elicitation/create's request params. Flattened
// from the schema's intersection: session scope (sessionId, optional
// toolCallId) + mode discriminator + message + the form schema.
type CreateElicitationParams struct {
	// SessionID is the session the question belongs to (schema:
	// ElicitationSessionScope.sessionId).
	SessionID string `json:"sessionId"`
	// ToolCallID optionally ties the form to a tool call (schema:
	// ElicitationSessionScope.toolCallId). seek omits it: the askuser tool
	// has no ACP-visible tool-call id at the point the question is raised.
	ToolCallID string `json:"toolCallId,omitempty"`
	// Mode is the elicitation mode discriminator; always "form" here.
	Mode string `json:"mode"`
	// Message is the human-readable prompt shown above the form.
	Message string `json:"message"`
	// RequestedSchema is the JSON Schema describing the fields.
	RequestedSchema ElicitationSchema `json:"requestedSchema"`
}

// ElicitationSchema is the form description: a JSON Schema object whose
// properties must be primitive types.
type ElicitationSchema struct {
	// Type is the schema discriminator; always "object".
	Type string `json:"type"`
	// Title is an optional form title.
	Title      string                               `json:"title,omitempty"`
	Properties map[string]ElicitationPropertySchema `json:"properties,omitempty"`
	// Required is left empty on purpose: the free-text "other" field is an
	// alternative to the enum, so requiring the enum would make typing your
	// own unanswerable.
	Required []string `json:"required,omitempty"`
}

// ElicitationPropertySchema is one form field.
type ElicitationPropertySchema struct {
	// Type is the JSON Schema type: "string" or "array" here.
	Type string `json:"type"`
	// Title is the field label.
	Title string `json:"title,omitempty"`
	// Description is secondary text under the label.
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	// OneOf lists TITLED single-select options (schema: EnumOption). seek
	// prefers this over Enum for single-select because it carries the
	// human label and the muted description.
	OneOf []EnumOption `json:"oneOf,omitempty"`
	// Items describes array elements (multi-select).
	Items *ElicitationItems `json:"items,omitempty"`
	// MinItems / MaxItems bound an array field.
	MinItems int `json:"minItems,omitempty"`
	MaxItems int `json:"maxItems,omitempty"`
}

// EnumOption is one titled choice (schema: EnumOption) — the const the
// client echoes back, plus the label the human reads.
type EnumOption struct {
	Const       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// ElicitationItems describes a multi-select's elements. The titled (anyOf)
// branch must have no `type` key: `"type":""` routes it to the schema's
// unvalidated catch-all branch on some SDK versions, hence omitempty.
type ElicitationItems struct {
	Type  string       `json:"type,omitempty"`
	Enum  []string     `json:"enum,omitempty"`
	AnyOf []EnumOption `json:"anyOf,omitempty"`
}

// ElicitationResponse is the decoded reply to one elicitation/create call.
type ElicitationResponse struct {
	// Action is "accept" / "decline" / "cancel" (or "" for an unknown
	// spelling, which callers must treat as no answer).
	Action string
	// Content is the accepted form payload; nil unless Action == accept.
	Content map[string]json.RawMessage
}

// Accepted reports whether the user submitted the form.
func (r ElicitationResponse) Accepted() bool { return r.Action == ElicitationAccept }

// String returns content[key] as a string, or "" when absent / not a
// string. A non-string value is a client bug, not a new answer type: the
// field was declared as a string.
func (r ElicitationResponse) String(key string) string {
	raw, ok := r.Content[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// Strings returns content[key] as a string slice, or nil when absent or not an
// array; non-string elements are dropped.
func (r ElicitationResponse) Strings(key string) []string {
	raw, ok := r.Content[key]
	if !ok {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// ParseElicitationResponse decodes an elicitation/create reply; a malformed
// body or unknown action gives an empty Action, meaning no answer.
func ParseElicitationResponse(raw []byte) ElicitationResponse {
	var body struct {
		Action  string                     `json:"action"`
		Content map[string]json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return ElicitationResponse{}
	}
	switch body.Action {
	case ElicitationAccept:
		return ElicitationResponse{Action: ElicitationAccept, Content: body.Content}
	case ElicitationDecline, ElicitationCancel:
		return ElicitationResponse{Action: body.Action}
	default:
		return ElicitationResponse{}
	}
}
