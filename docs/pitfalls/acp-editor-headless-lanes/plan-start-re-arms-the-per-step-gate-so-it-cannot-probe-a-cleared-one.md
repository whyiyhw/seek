### plan(start) re-arms the per-step gate — it cannot probe "was preApproved cleared?"
- **Saw**: c_n4p44k run ⑩ prompted "the pre-approval should be gone — call `plan(start,2)` then write"; the write auto-passed and the run proved nothing either way
- **Why**: `planBridge.StepChanged` (cmd/seek/planbridge.go) sets `SetPreApproved(true)` whenever `batch && currentIdx >= 0` — `plan(start)` **is** the arming action, so starting a step inside the probe rebuilds the grant under test
- **Fix**: the disarm probe must issue the dangerous call with **no** `plan(start)` in that turn (out-of-cwd write or bash; in-cwd writes never ask, see `prefGate`). Arm and disarm are two separate prompts (c_n4p44k)
- **Lesson**: a "gate should be closed" assertion must not touch the gate's own inputs — pick an observable the mechanism under test does not also write
- **Refs**: `docs/evidence/c_n4p44k/evidence.md` §F3, `docs/pitfalls/acp-editor-headless-lanes/acp-e2e-in-cwd-writes-are-prefgate-safe-no-question-frame.md`
