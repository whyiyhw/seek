### ACP request_permission can overtake earlier tools' session/update frames
- **Saw**: reject_always e2e flaked: bash #2 ran (upstream got its tool result), yet the read's `request_permission` arrived before bash #2's `tool_call`/`tool_call_update`.
- **Why**: updates ride the agent event channel, drained by `acpBackend.Prompt`'s loop; `request_permission` is written by `srv.Call` straight from the tool goroutine, so it skips frames still buffered.
- **Fix**: lane ⑤ (`driveRejectAlwaysTurn`) collects frames order-agnostically: it waits for the deny text AND the response, and fails on any `execute` permission frame.
- **Lesson**: in ACP tests, assert sets of frames, not their wire order across updates and agent→client requests; a strict-order wait drops the frame it should catch.
- **Refs**: `cmd/seek/acp_approval_e2e_test.go`, card c_4v62el.
