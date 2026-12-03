### Trust prompt must run pre-bubbletea — askuser channel isn't drained yet
- **Saw**: the initial plan routed the shell-hooks trust dialog through `internal/askuser.Policy`, but Gate runs at main.go ~line 920 while `askPolicy.SetAskFn` gets its callback only at ~line 1145; that callback pushes onto a channel the not-yet-started TUI loop should drain — any pre-TUI askuser call blocks forever.
- **Why**: askuser is a TUI-coupled async primitive — SetAskFn expects a goroutine on the other end; nothing works before `tea.NewProgram(...).Run()` spins up.
- **Fix**: a separate `stdinTrustPrompt` in `cmd/seek/hooks_trust.go` reads stdin when isatty=true, refuses when not — piped / non-TTY launches auto-refuse rather than hang.
- **Lesson**: not every "ask the user" needs askuser.Policy — pre-bubbletea questions belong on stdin, post-bubbletea ones in the policy; two paths cost one ~80-line file, unifying them costs reworking the TUI start order.
- **Refs**: `cmd/seek/hooks_trust.go`, `internal/askuser/askuser.go` (the policy deliberately NOT used here)
