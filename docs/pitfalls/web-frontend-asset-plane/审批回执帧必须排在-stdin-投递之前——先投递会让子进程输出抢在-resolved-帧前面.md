### 审批回执帧要排在 stdin 投递之前——先投递会让子进程的输出抢在 resolved 帧前面

- **Saw**: `TestWeb_ApprovalChildRoundTrip` 在 CI 上偶发翻红，报 `frame order: got "delta" {…"decision":…}, want event "approval"`；本机连跑 120 次全绿。
- **Why**: `decideApproval` 先调 `decide(decision)`（写子进程 stdin），再 `broadcastApproval(e)` 广播 resolved 回执。子进程读到决定后立刻把内容吐回 stdout，executor 的 reader goroutine 把它推进 SSE 通道——两条写入同一 SSE 通道的路径没有先后保证，谁先抢到锁谁先出帧。本机负载低、进程调度快，几乎总是回执先；CI 的共享 runner 上不成立。这是**真实的客户端可见帧序缺陷**（页面收到一条不知所云的 delta 先于回执），不是测试过敏。
- **Fix**: 回执先行——`v := e.view(); f.broadcastApproval(e)` 挪到 `decide(decision)` 之前。广播只做「入队」，不阻塞；`decide` 仍在锁外调用（它会重入），顺序调整不引入持锁回调。
- **Lesson**: 一个 handler 同时「通知 UI」和「唤醒生产者」时，**通知必须排在唤醒之前**——否则生产者的输出天然快于通知，构成一条无法靠客户端兜底的乱序。断言帧序的测试是这类缺陷的唯一探针；先看它是否只在 CI 红再决定「修测试」还是「修代码」，因为「本机连跑 N 次全绿」恰恰是竞态的典型指纹。
- **Refs**: `internal/controlplane/webfrontend_approval.go` `decideApproval`; `internal/controlplane/executor.go` `writeDecision`; `internal/controlplane/webfrontend_approval_child_test.go`
