<!-- pitfalls-absorbed: original-section: go -->
### [已吸收] System prompt advertised non-existent `limit` parameter → resolved by accepting `limit` with max-50 enforcement
- **Saw**: every `read` call passing `"limit": N` was rejected with `json: unknown field "limit"`, wasting a round-trip.
- **Why**: `cmd/seek/main.go`'s prompt listed `read(path, offset?, limit?)` and said "Always pass limit when reading an unfamiliar file", but `limit` was gone from the JSON Schema (AGENTS.md §Tool usage workflow item 3) to enforce the 50-line max without a bypass.
- **Fix**: `limit` is back in the schema with `maximum: 50` plus server-side rejection `"read: limit must be at most 50, got %d"`; touched `internal/tools/read/read.go` (schema, Args, validation), `internal/tools/read/read_test.go`, `cmd/seek/main.go` prompt, `AGENTS.md`/`CLAUDE.md`.
- **Lesson**: when the model systematically passes one, accept it in the schema with a max, rejecting invalid values with a clear error — not `additionalProperties: false` or silent clamping; `maximum` informs the LLM, server-side validation enforces.
- **Refs**: `cmd/seek/main.go:74`, `internal/tools/read/read.go:23-31,68-78`, `AGENTS.md:40,59`
- **已吸收**: 标题主语「50 行上限」已被取代——`read` 现为 `limit` 默认 200、`maximum: 200`（`internal/tools/read/read.go` `defaultMaxLimit`），越界报 `read: limit=%d exceeds maximum (%d)…`，`TestRead_LimitParamValidation`（`limit=201` 被拒）钉住；照本条的 50 与旧错误串去做会走偏。Lesson「schema 里接受参数并给 maximum、服务端越界报清晰错误」已由该 schema + 运行时校验 + 测试执行。
