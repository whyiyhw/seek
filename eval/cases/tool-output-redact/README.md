# tool-output-redact

**Probes**: output-side credential redaction (card c_ple2ns,
`internal/redact`, wired at `buildToolResultMsg` in `pkg/agent`): a
credential **value** a tool prints must not reach the model or the
persisted session JSONL; the masked form carries the fixed marker
`[redacted]`.

**Why**: `internal/redact`'s unit tests and `pkg/agent/redact_seam_test.go`
drive a stub tool in-process. This case exercises the REAL binary, the
real bash tool and the real session file: the scripted model calls
`bash cat leak.txt`, `leak.txt` quotes the value of `EVAL_REDACT_TOKEN`
(a name `childenv.IsCredential` accepts — contains `TOKEN` — and a
value ≥ 8 chars, the candidate set `redact.FromEnv` builds from seek's
own process env).

**Shape**: `runner.sh` — one saved `seek -yolo -json` run against
`eval/tools/fake_scripted_endpoint.py` (fake key, $0 API) with `LOG=`
recording every request body. The assertion is on two persisted artifacts,
not on the in-memory message:

- the request bodies the endpoint received (what the model was shown);
- the session JSONL written under the isolated `SEEK_HOME`
  (`sessions/<sid>.jsonl`).

**Assertions** (`runner_fact` lines):

- `raw_tool_output_had_secret` — **positive anchor**: the `-json`
  `tool_end.result` of the bash call really carried the secret (the cat
  ran). Without it a failed command would make the absence checks
  vacuously green.
- `requests_secret_absent` / `requests_marker_present` — no request body
  carries the secret and at least one carries `[redacted]`.
- `session_saved` — a session JSONL exists under the isolated
  `SEEK_HOME`.
- `session_secret_absent` / `session_marker_present` — the same two
  checks on disk.

**Not asserted on purpose**: the `-json` stdout `tool_end.result` is the
raw tool result (emitted before the message-shaped redaction) and is not
persisted — the contract under test is the model-visible message and the
transcript file.

**Status**: `record_only: true` — an observation case for the nightly
trend; not in `lane-release`.
