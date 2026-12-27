// Package enterworktree implements the `enter_worktree` tool — the LLM-facing
// surface over worktree.Manager.Create.
package enterworktree

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/worktree"
)

var schemaBytes = []byte(`{
  "type": "object",
  "properties": {
    "branch": {
      "type": "string",
      "description": "Branch name to create or use. Auto-generated as seek/wt/<id> when omitted — the seek/ prefix keeps these out of the user's default tab-completion."
    },
    "base": {
      "type": "string",
      "description": "Base commit, branch, or tag to branch from. Defaults to HEAD."
    }
  },
  "additionalProperties": false
}`)

const description = `Create a seek-managed git worktree under ~/.seek/projects/<pid>/worktrees/<id>/. Useful when you want to try a change without touching the user's working copy — write/edit/bash run there in isolation, then call exit_worktree to discard, keep, or auto-clean when done. The worktree's branch is recorded under refs/seek/worktrees/<id> (out of the user's default refspec so push won't carry it). Returns the absolute path + branch — pass the path to exit_worktree when you're done.`

// Args is the strict-decode target. JSON tags must match
// schemaBytes field names exactly (UnmarshalStrict rejects
// mismatches).
type Args struct {
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
}

// New(nil) is a programmer error: without a worktree manager the tool is not
// registered at all.
type Tool struct {
	mgr *worktree.Manager
}

// New constructs the tool. mgr must be non-nil; nil is a
// programmer error (host should branch on git availability and
// omit tool registration entirely rather than reach this path).
func New(mgr *worktree.Manager) *Tool {
	if mgr == nil {
		panic("enterworktree: New called with nil Manager — host program did not wire internal/worktree")
	}
	return &Tool{mgr: mgr}
}

func (*Tool) Name() string            { return "enter_worktree" }
func (*Tool) Description() string     { return description }
func (*Tool) Schema() json.RawMessage { return schemaBytes }

// Execute creates a new worktree and returns the [worktree:
// created path=... branch=...] wire-format string. The prefix is
// byte-stable contract; the part after the closing `]` is detail
// the model parses verbatim into the next exit_worktree call.
//
// Failure paths return (errorMessage, nil) — the model reads the
// failure string and decides whether to retry or escalate. The
// error return value is reserved for argument-parsing bugs.
func (t *Tool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var a Args
	if err := tools.UnmarshalStrict("enter_worktree", raw, &a,
		"branch", "base"); err != nil {
		return "", err
	}

	wt, err := t.mgr.Create(ctx, a.Branch, a.Base)
	if err != nil {
		// Wire-format failure: model reads "worktree: failed"
		// prefix and decides. The git stderr is included verbatim
		// in the hint so debugging information isn't lost.
		return fmt.Sprintf("[worktree: failed reason=create_error] %s", err.Error()), nil
	}
	return fmt.Sprintf("[worktree: created path=%s branch=%s base=%s]", wt.Path, wt.Branch, wt.Base), nil
}

// Not marked ReadOnly: Create mutates the filesystem and git state, and serial
// dispatch keeps orphan-worktree recovery simple.
var _ tools.Tool = (*Tool)(nil)
