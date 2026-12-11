### internal/session cannot import pkg/agent — test-only import cycle
- **Saw**: `go build ./...` clean after `internal/session` imported `pkg/agent` (for `IsMachineUserMessage`), but `go vet ./pkg/agent` failed: `import cycle not allowed in test` (`subagent_notice_test.go` → `internal/subagent` → `internal/session` → `pkg/agent`).
- **Why**: non-test deps were acyclic; `pkg/agent`'s in-package tests add the back edge, which only test builds see.
- **Fix**: recognizer moved to leaf `internal/machineuser` (pkg/deepseek + stdlib, kernel list); `pkg/agent` re-exports the old names.
- **Lesson**: logic storage-side packages need goes in a leaf, never in `pkg/agent`; check a new import with `go vet` on the importee's tests, not `go build`.
- **Refs**: `internal/machineuser/machineuser.go`, `pkg/agent/machineuser.go`, `internal/session/title.go`
