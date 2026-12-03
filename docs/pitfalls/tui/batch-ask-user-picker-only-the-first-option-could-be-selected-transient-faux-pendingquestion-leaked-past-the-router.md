### Batch ask_user picker: only the first option could be selected (transient faux pendingQuestion leaked past the router)
- **Saw**: 多问题 `ask_user` picker：回车落在默认行（option 0）正常；任何别的选项（先方向键移动）静默无反应。
- **Why**: `handleBatchKey` 每次按键造一个临时 faux `m.pendingQuestion` 带私有 `Reply` 通道，其 in-progress 分支返回时没清字段；router 先查 `pendingQuestion` 后查 `pendingBatch`，下一次按键就完成进了上一键遗留的孤儿通道。option 0 逃过一劫：它在一次 `handleBatchKey` 调用内就完成。
- **Fix**: (1) router 先查 `pendingBatch`；(2) in-progress 分支置 `m.pendingQuestion = nil`。两者即纵深防御。
- **Lesson**: 「借字段—委托—还原」只有在每条退出路径都清字段时才安全；且它只在两次按键跨 router 时显形（直接测 `handleBatchKey` 会重建 faux 请求、把泄漏掩掉），`TestHandleKey_BatchSingleSelect_NonFirstOption` 走 `handleKey` 才能抓到。
- **Refs**: `internal/tui/update_key.go:handleKey`, `internal/tui/update_modal.go:handleBatchKey`, `internal/tui/update_batch_test.go:TestHandleKey_BatchSingleSelect_NonFirstOption`
