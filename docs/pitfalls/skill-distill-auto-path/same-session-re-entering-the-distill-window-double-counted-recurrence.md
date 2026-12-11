### Same session re-entering the distill window double-counted recurrence
- **Saw**: c_jqwd72：`StrengthenDraft` 逐 merge 累计；同 session 重进窗口（mtime 晚于 watermark：state 重置/批次重叠）→ 单 session draft 达 recurrence 2 → "reviewable"，击穿两独立 session 闸门（c_jdwywj）。
- **Why**: 窗口按 mtime 划（`prev < UpdatedAt ≤ watermark`，`internal/skilldistill/auto.go:runBatch`）；watermark 是可重置 state 文件，下游无幂等。
- **Fix**: `StrengthenDraft`（merge 咽喉，含写竞争 fallback）按 SessionID 去重：`src` 已在 `sources` 则全 no-op（不计数，不追加 source/evidence/trace，不 bump UpdatedAt）；空 SessionID 不去重。
- **Lesson**: watermark 只保批次 at-most-once，不保计数；计数须在自增处按 session 去重。
- **Refs**: `internal/skillmgr/draft.go:StrengthenDraft`, `internal/skilldistill/auto_test.go:TestAutoPath_SameSessionReentryNoRecount`, `docs/prd/feature-skill-distill.md` §4
