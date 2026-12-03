### 审批回执帧要排在 stdin 投递之前——先投递会让子进程的输出抢在 resolved 帧前面

- **Saw**: `TestWeb_ApprovalChildRoundTrip` 在 CI 上偶发翻红，报 `frame order: got "delta" {…"decision":…}, want event "approval"`；本机连跑 120 次全绿。
- **Why**: `decideApproval` 先调 `decide(decision)`（写子进程 stdin），再 `broadcastApproval(e)` 广播回执；子进程读到决定立刻吐回 stdout，reader goroutine 推进 SSE 通道——两条写同一通道的路径无先后保证。本机负载低几乎总回执先，CI 共享 runner 上不成立。
- **Fix**: 回执先行——`v := e.view(); f.broadcastApproval(e)` 挪到 `decide(decision)` 之前。广播只入队不阻塞；`decide` 仍在锁外调用（它会重入）。
- **Lesson**: handler 同时「通知 UI」和「唤醒生产者」时，**通知必须排在唤醒之前**，否则生产者输出天然快于通知。「本机连跑 N 次全绿」正是竞态指纹。
- **Refs**: `internal/controlplane/webfrontend_approval.go` `decideApproval`; `internal/controlplane/executor.go` `writeDecision`; `internal/controlplane/webfrontend_approval_child_test.go`
