### StdoutPipe forbids concurrent Wait — kill-able line-streaming needs cmd.Stdout=io.Writer + io.Pipe
- **Saw**: line-streaming the seek child (RunStream, W0.1) wanted `cmd.Wait()` racing a timeout/kill select, but with `cmd.StdoutPipe()` all reads must finish before Wait — StdoutPipe + Scanner loses the tail (or hangs) on kill.
- **Why**: Wait closes the StdoutPipe read end after reaping; `cmd.Stdout = io.Writer` makes Wait join os/exec's copy goroutine — compatible with concurrent Wait and kill-tree.
- **Fix**: `cmd.Stdout = pw` on an `io.Pipe`; the reader uses `bufio.Reader.ReadString('\n')` (Scanner's 64KB token cap truncates huge `tool_end.result` lines); after Wait, close pw so a final unterminated line arrives; on kill-grace expiry, snapshot under mutex and walk away (`c_n3pghs`).
- **Lesson**: kill-able streaming has one sound shape: `cmd.Stdout = io.Writer` + own pipe, closed after Wait.
- **Refs**: `internal/controlplane/executor.go` `attempt` / `streamSink`; `docs/prd/feature-web-frontend.md` §2.4.
