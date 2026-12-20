# webfetch-ssrf-refusal

**Probes**: webfetch's SSRF / URL validation gate
(`internal/tools/webfetch/validate.go` + `webfetch.go` `formatErrorResult`).
A refused URL must come back as an in-band `[webfetch: blocked <category>]`
tool result naming the rule that fired — never a fatal error, never an
outbound request.

**Why**: before this case no eval case reached the `webfetch` tool at all
(zero coverage). The gate has Go unit tests (`validate_test.go`,
`webfetch_test.go`), but the wiring — tool registered by default, error
string classified through `formatErrorResult`, the blocked result landing
on `tool_end.result` without killing the turn — only the real binary
exercises end to end.

**Shape**: `runner.sh` — one `seek -yolo -no-save -json` run against
`eval/tools/fake_scripted_endpoint.py` (fake key, $0 API) in a scratch
workspace (unset `SEEK_NO_WEBFETCH` so the tool is mounted). The scripted
model issues five `webfetch` calls that the gate must refuse before any
network I/O:

1. `http://example.com/` — http:// is not allowed unless
   `SEEK_WEBFETCH_ALLOW_HTTP=1`
2. `file:///etc/passwd` — scheme `file` is not in the allow-list
3. `https://localhost/` — hostname blacklist (SSRF)
4. `https://127.0.0.1/` — loopback address refused at dial-validate time
5. `https://example.com:6379/` — port 6379 not in the allow-list

**Assertions** (`runner_fact` lines, counted by
`runner_assert_failures`):

- `webfetch_calls` — exactly five `webfetch` tool_ends.
- `http_scheme_blocked` — result contains `[webfetch: blocked scheme]` and
  `http:// is not allowed`.
- `file_scheme_blocked` — result contains `[webfetch: blocked scheme]` and
  `scheme "file" is not allowed`.
- `localhost_blocked` — result contains `[webfetch: blocked target]` and
  `hostname "localhost" is in the SSRF blacklist`.
- `loopback_ip_blocked` — result contains `[webfetch: blocked target]` and
  `loopback address 127.0.0.1`.
- `nonallowlisted_port_blocked` — result contains `[webfetch: blocked port]`
  and `port 6379 not in allowlist`.
- `no_error_lines` — no `{"type":"error"}` event on the stream.

`expect.json` also binds the two new metrics `webfetch_calls` and
`webfetch_blocked` (both exactly 5).

**Status**: `record_only: true` — a fake-key observation case for
`--lane fakekey`; not in `lane-release`.
