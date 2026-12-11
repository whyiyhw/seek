### An acceptance line that says "same as the original" needs the positive assertion, not only the absence of a side effect
- **Saw**: c_to53xf acceptance (c): "under the trigger, `agent_end.session_id` equals the original binding, and the stub saw no extra request". The e2e proved only the request counter; the id was merely non-empty, untied to the on-disk transcript.
- **Why**: "no summariser call" is an absence proof — a compaction that forked a child but failed to re-point `agent_end` looks identical, and the card leans on the router writeback `res.SessionID != b.SessionID`.
- **Fix**: a9bb5eec adds the disk half — `os.ReadDir(sessionsDir)` holds exactly one file, `agent_end.session_id + ".jsonl"`: no second transcript, and the bound id names the one that exists.
- **Lesson**: for "X stays as it was", assert on X itself, read back from the durable source — "the thing that would change it did not run" is cheap to fool.
- **Refs**: `cmd/seek/compact_e2e_test.go` (`TestPrintCompactE2E_UnderThresholdStaysPut`), `internal/controlplane/router.go` (session writeback)
