package memorytool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/whyiyhw/seek/internal/memory"
	"github.com/whyiyhw/seek/internal/tools"
)

// ----- memory_archive -----

var archiveSchema = []byte(`{
  "type": "object",
  "properties": {
    "name":   {"type": "string", "description": "Entry name (kebab-case, as passed to memory_remember or memory_observe)."},
    "reason": {"type": "string", "description": "Why this entry is being archived (audit trail; guards against accidental archivals)."}
  },
  "required": ["name", "reason"],
  "additionalProperties": false
}`)

const archiveDescription = "Move a project-memory entry to the archive: it leaves the active M-index (no longer injected) but keeps its content in archived.jsonl, readable via `seek memory list --archived`. Use this to curate without waiting for the decay-score GC — the entry is wrong, or a newer one superseded it. Archived entries are not returned by memory_recall."

// Archive is the memory_archive tool.
type Archive struct {
	project *memory.Project
}

// NewArchive constructs the archive tool. project may be nil — in that
// case Execute returns a fixed message so the model knows memory isn't
// available this session.
func NewArchive(project *memory.Project) Archive {
	return Archive{project: project}
}

func (Archive) Name() string            { return "memory_archive" }
func (Archive) Description() string     { return archiveDescription }
func (Archive) Schema() json.RawMessage { return archiveSchema }

type archiveArgs struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

func (t Archive) Execute(_ context.Context, raw json.RawMessage) (string, error) {
	var a archiveArgs
	if err := tools.UnmarshalStrict("memory_archive", raw, &a, "name", "reason"); err != nil {
		return "", err
	}
	if a.Name == "" {
		return "", tools.MissingField("memory_archive", "name", raw, "name", "reason")
	}
	if a.Reason == "" {
		return "", tools.MissingField("memory_archive", "reason", raw, "name", "reason")
	}
	if t.project == nil {
		return "", errors.New("memory_archive: memory is not available in this session")
	}

	if err := t.project.Archive(a.Name, a.Reason); err != nil {
		if errors.Is(err, memory.ErrNotFound) {
			return fmt.Sprintf("memory_archive: entry %q not found", a.Name), nil
		}
		return "", fmt.Errorf("memory_archive: %w", err)
	}

	return fmt.Sprintf("archived %q (reason: %s)", a.Name, a.Reason), nil
}
