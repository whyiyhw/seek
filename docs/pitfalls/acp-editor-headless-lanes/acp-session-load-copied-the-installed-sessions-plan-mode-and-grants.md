### ACP session/load copied the installed session's plan mode and grants
- **Saw**: with session A in plan mode holding a `reject_always(bash)`, loading B made B read-only (modes said `plan`) and silently refused B's bash; an `allow_always` leaked the same way.
- **Why**: LoadSession built B's entry from `b.policy.Workflow()` / `AlwaysAllowKinds()` / `AlwaysDenyKinds()` — the shared policy's live values, i.e. A's. Correct when one process held one session ("load keeps semantics"), a cross-session leak once P1-2 made sessions a table.
- **Fix**: c_zovzdr — `loadPermissionAxes`: an id this process already holds keeps its own axes, any other starts at None with no lists; load installs them on the policy like `activate` does.
- **Lesson**: after turning a singleton into a table, grep every read of the shared register in constructors — "copy the live value" was the single-instance idiom and becomes a leak.
- **Refs**: `cmd/seek/main.go` LoadSession / loadPermissionAxes, `cmd/seek/acp_load_axes_test.go`.
