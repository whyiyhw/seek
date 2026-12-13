### In-cwd writes are prefGate-safe — ACP e2e can't assert a permission question for them
- **Saw**: e2e (c_c3g5np) asserted that after `set_mode default` the next write must come back as `session/request_permission`; the write landed silently and the assertion failed
- **Why**: `permission.go` prefGate treats write/edit whose path is inside the session cwd as **not dangerous** → returns nil without consulting askFn, under **every** pref (Ask included). Only out-of-cwd paths, bash, and the other dangerous kinds ask. The plan-execute preApproved fast-path is therefore not the only silent-write path — a plain cwd write is one too
- **Fix**: assert on observables that actually track workflow: the plan-execute reminder riding the next user message (mode label), the wire `current_mode_update`, or probe with bash (dangerous at every pref) instead of an in-cwd write
- **Lesson**: before asserting "X must prompt", read prefGate's dangerous table — the gate's silence is a decision, not a bug
