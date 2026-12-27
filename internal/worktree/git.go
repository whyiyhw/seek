package worktree

import (
	"bytes"
	"context"

	"github.com/whyiyhw/seek/internal/childenv"
)

// GitRunner is the indirection that lets tests substitute a fake `git` binary.
//
// EXPORTED so cross-package tests (e.g. internal/tools/enterworktree) can
// construct a Manager with a scripted runner via NewManagerWithRunner.
type GitRunner func(ctx context.Context, cwd string, args ...string) (stdout, stderr string, err error)

// Output captured into byte buffers — git errors (non-zero exit) are returned
// with stdout/stderr intact so callers can surface the precise message to the
// LLM / user.
func runGitReal(ctx context.Context, cwd string, args ...string) (string, string, error) {
	cmd := childenv.Git(ctx, cwd, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
