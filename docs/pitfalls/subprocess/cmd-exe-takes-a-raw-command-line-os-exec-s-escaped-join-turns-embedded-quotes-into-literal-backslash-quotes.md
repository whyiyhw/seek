### cmd.exe takes a raw command line: os/exec's escaped join turns embedded quotes into literal `\"`
- **Saw**: only on windows-latest, `TestACPDenyE2E_*` reported every sentinel missing: `echo ran > "C:\…\deny-e2e-ran-3"` never wrote the file.
- **Why**: the bash tool runs `exec.Command("cmd.exe", "/C", command)`. os/exec joins Args with `syscall.EscapeArg`, so an embedded `"` becomes `\"`; cmd.exe has no backslash escape and sees the target `\C:\…\f\`, which cannot exist. `cmd.exe /C` is the documented exception (`os/exec.Command`, `SysProcAttr.CmdLine`).
- **Fix**: the bash tool sets `SysProcAttr.CmdLine = cmd.exe /S /C "<command>"` with `Args` cleared (`useRawCmdLine`, `cmdExeCmdLine`). `/S` strips exactly the outer pair.
- **Lesson**: a *command string* for cmd.exe goes through raw `SysProcAttr.CmdLine`, never the Args join.
- **Refs**: `internal/tools/bash/bash_windows.go` (`useRawCmdLine`), `cmd/seek/acp_deny_e2e_test.go`, `go doc os/exec.Cmd` SysProcAttr.CmdLine
