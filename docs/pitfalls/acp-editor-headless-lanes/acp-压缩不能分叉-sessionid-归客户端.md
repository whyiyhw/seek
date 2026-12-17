### ACP 压缩不能分叉：sessionId 归客户端，分叉会把对话甩到客户端不知道的 id 上
- **Saw**: 把 TUI / `-p` 的 fork-snapshot 压缩照搬到 ACP 时，压缩后客户端仍拿旧 sessionId 发 prompt；进程一重启，`session/load` 旧 id 读回的是没压缩的全量历史。另外未生成标题的会话，压缩后列表标题会跳成下一条用户消息。
- **Why**: ACP 的 sessionId 就是 transcript id，由编辑器持有，协议里没有「服务端换 id」的动词；fork-snapshot 让旧 id 当快照、新 id 继续聊，方向正好反了。标题由首条人类消息推导，摘要对的 user 轮是机器写的、会被跳过。
- **Fix**: `compact.InPlace`：活 id 不动、留摘要对，完整历史复制到新 id 的归档（`Session.Archive`，保留原 ParentID），活会话 ParentID 指向归档；重置前把推导出的标题写进头部。
- **Lesson**: 改写会话历史之前先问「这个 id 由谁持有」。id 在客户端手里时，要换的是归档的 id，不是活会话的 id。
- **Refs**: `cmd/seek/acp_compact.go`、`internal/compact/compact.go` `InPlace`、docs/guide-budget.md §2.5
