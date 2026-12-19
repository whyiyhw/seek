package memorytool

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/whyiyhw/seek/internal/memory"
	"github.com/whyiyhw/seek/internal/tools"
)

// ----- memory_observe -----

var observeSchema = []byte(`{
  "type": "object",
  "properties": {
    "name":    {"type": "string", "description": "kebab-case unique key."},
    "tagline": {"type": "string", "description": "One line shown in the M-index: a reusable lesson or decision, not a bug report."},
    "content": {"type": "string", "description": "Full rationale: what was decided, why, alternatives rejected. ≤500 words."},
    "tags":    {"type": "array", "maxItems": 10, "items": {"type": "string"}, "description": "Optional tags; the FIRST tag sets the entry's M-index group."}
  },
  "required": ["name", "tagline", "content"],
  "additionalProperties": false
}`)

const observeDescription = "Save a durable project lesson or decision to M on strong signals: the user confirms a design decision, corrects you onto an alternative, states a constraint, or you fix something worth a reusable lesson. Not for casual talk, undecided states, or unfixed bugs (M is not a bug tracker); if the name is taken, use memory_amend instead. Returns immediately — async V4-Flash dedup + value check decides whether it is persisted."

// Observe is the memory_observe tool. It returns empty string immediately and
// enqueues the entry for async filtering via the Hook.
type Observe struct {
	project *memory.Project
	// enqueue is injected by the Hook at construction time. It starts the async
	// filter goroutine. nil = memory unavailable (tool returns error).
	enqueue func(context.Context, memory.Entry)
}

// NewObserve constructs the observe tool. project may be nil (memory
// unavailable). enqueue is called by Execute to start the async filter;
// it must be non-blocking (launches goroutine internally).
func NewObserve(project *memory.Project, enqueue func(context.Context, memory.Entry)) Observe {
	return Observe{project: project, enqueue: enqueue}
}

func (Observe) Name() string            { return "memory_observe" }
func (Observe) Description() string     { return observeDescription }
func (Observe) Schema() json.RawMessage { return observeSchema }

type observeArgs struct {
	Name    string   `json:"name"`
	Tagline string   `json:"tagline"`
	Content string   `json:"content"`
	Tags    []string `json:"tags,omitempty"`
}

func (t Observe) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var a observeArgs
	if err := tools.UnmarshalStrict("memory_observe", raw, &a, "name", "tagline", "content", "tags"); err != nil {
		return "", err
	}
	for _, missing := range []struct {
		val   string
		field string
	}{
		{a.Name, "name"},
		{a.Tagline, "tagline"},
		{a.Content, "content"},
	} {
		if missing.val == "" {
			return "", tools.MissingField("memory_observe", missing.field, raw, missing.field)
		}
	}
	if len(a.Tags) > maxTags {
		return "", fmt.Errorf("memory_observe: too many tags (got %d, max %d)", len(a.Tags), maxTags)
	}

	if t.project == nil {
		return "memory is not available in this session (no project memory loaded)", nil
	}
	if t.enqueue == nil {
		return "memory_observe: async filter not available (hook not configured)", nil
	}

	entry := memory.Entry{
		Name:    a.Name,
		Tagline: a.Tagline,
		Content: a.Content,
		Tags:    a.Tags,
	}

	// Enqueue launches the async filter goroutine. Non-blocking.
	t.enqueue(ctx, entry)

	// Return empty string — the tool call succeeds silently. The TUI will
	// show a notification if the filter passes (via ResultChan).
	return "", nil
}
