### One lane derived twice drifts — `goal run` guarded its own bash but not its sub-agents'
- **Saw**: in `seek goal run` the main agent's `git push` was refused; a sub-agent's ran.
- **Why**: the main bash and the sub-agent runner each derived the lane; the second list lacked goal, and `""` silently means "no guard".
- **Fix**: `remoteGuardLane` names the lane once; both mount the same `remoteGuard` value.
- **Lesson**: a posture that holds for a whole process is one value, not one derivation per consumer. Test the delegated path: the direct one proves nothing about it.
- **Refs**: `cmd/seek/guard_policy.go`, `cmd/seek/subagent_glue.go` (`bashGuard`), `cmd/seek/remote_guard_e2e_test.go` (`TestRemoteGuardE2E_GoalSubagentGuarded`)
