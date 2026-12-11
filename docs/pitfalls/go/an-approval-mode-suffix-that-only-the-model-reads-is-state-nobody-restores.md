### An approval-mode suffix that only the model reads is state nobody restores
- **Saw**: after `seek -resume` an "auto-approve per step" plan acted ask-per-call: `plan(action="start", N)` closed the gate, not armed it.
- **Why**: only carrier: the `(auto-approve-per-step)` tag `propose.approveResult` appends after `[plan: approved]`; `plan/reconstruct.go` matched the strict prefix only; `planBridge.batch` isn't saved.
- **Fix**: `ReconstructFromTranscript` returns 3rd value `batchApproval`; `cmd/seek/main.go` installs it via `planBridge.RestoreApprovalMode` before `planTool.Restore`, through `StepChanged` (sole re-armer of `preApproved`); `TestReconstruct_BatchApprovalTagRestored`/`_ReadFromLatestApproval`, `TestRestoreApprovalMode_*`.
- **Lesson**: a model-only tag beside a parsed marker is state — restore returns every optional bit in one call.
- **Refs**: `internal/tools/propose/propose.go:approveResult`,`internal/tools/plan/reconstruct.go` (`batchTag`), `cmd/seek/planbridge.go:RestoreApprovalMode`,`internal/tui/update_agent.go:persistSession`,`docs/prd/archive/notes-event-sourcing-adoption.md`,c_idinaj,c_n2k6qi
