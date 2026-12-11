### rawOutput as a bare string renders an empty tool card in Paseo
- **Saw**: Paseo bash/git/read/grep/webfetch cards showed only the command (`$ git log`); `edit` (diff), kind=`other` were fine.
- **Why**: with text content blocks banned (3c1c03a2), non-JSON detail rode `rawOutput` as a plain string; `mapToolDetail` runs `readRecord(snapshot.rawOutput)` (non-object→null) before per-kind builders read `["output","text"]`/`["content","text"]`/`["result",…]`; only `buildDefaultToolDetail` (kind `other`) shows raw.
- **Fix**: `acpToolOutput` (`cmd/seek/main.go`, live + session/load replay) wraps per kind: execute →`{output, exitCode?}` (code from bash's `$ cmd\n(exit=N` header), read/search →`{content}`, fetch →`{result}`, failure →`{error}`; edit/other unchanged. c_7caqcj.
- **Lesson**: on the wire ≠ rendered — read the client's builder (Paseo.app's `app.asar` is readable JS); the still-working kind is the control.
- **Refs**: `cmd/seek/acp_test.go` `TestACPToolOutput*`; `acp-toolcallcontent-has-no-shape-…`.
