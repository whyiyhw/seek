### The new `modelcap.Files` gate was applied to the DeepSeek lane too — `deepseek-v4-pro` (and every freeform id) silently lost file input
- **Saw**: `@report.pdf` on the DeepSeek lane with an off-table id produced `[file: report.pdf — 当前模型不支持文件输入，用 /model 选一个支持文件的模型]`; the base commit uploaded fine.
- **Why**: the change replaced the lane gate with `modelcap.Files(model)` unconditionally: modelcap answers "does this MODEL's wire carry a document part" (second-tier ids only); the DeepSeek-lane question is account-level — the Files API parses server-side, chat part is a `file_id`.
- **Fix**: `Router.routeOne` gates only if `r.client == nil`; `TestRoute_DeepSeekLaneIgnoresModelTable` pins `deepseek-v4-pro`, a freeform id, `""`.
- **Lesson**: when a capability table becomes the authority, audit every replaced call site — each answers a different question ("which lane?" vs "which model?").
- **Refs**: `internal/fileroute/fileroute.go:routeOne`、`internal/fileroute/fileroute_test.go:TestRoute_DeepSeekLaneIgnoresModelTable`、`internal/modelcap/modelcap.go`
