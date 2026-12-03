### `seek -upgrade` returned raw "permission denied" — users couldn't see they needed sudo
- **Saw**: plain `seek -upgrade` hit `upgrade: replace /usr/local/bin/seek: rename ... permission denied` — the one-liner ships the binary via `sudo tar -xz` (root-owned dir), so `os.Rename` fails non-sudo and nothing said "try sudo".
- **Why**: `internal/upgrade/replace.go:replaceBinary` wrapped the rename verbatim (`fmt.Errorf("upgrade: replace %s: %w", ...)`) — fine for `errors.Is(err, fs.ErrPermission)` chaining but it doesn't suggest the fix.
- **Fix**: on `errors.Is(err, fs.ErrPermission)` rewrite to `upgrade: cannot write <path> — requires elevated privileges. Try: sudo seek -upgrade`; `replace_windows.go` says re-run as Administrator; tests chmod a dir `0o555`.
- **Lesson**: an OS error with a known remediation its own message doesn't suggest should be rewritten at the boundary — one `if errors.Is` branch.
- **Refs**: `internal/upgrade/replace.go:replaceBinary`, `replaceBinary`, `internal/upgrade/replace_windows.go:replaceBinary`, `TestReplaceBinary_PermissionDeniedHintsSudo` / `TestReplaceBinary_NonPermissionErrorPreservesWrap` / `TestReplaceBinary_HappyPath`
