### A hook registered on the shared Registry fires in EVERY agent that shares it — including subagent children
- **Saw**: `hooksReg.Register(subagent.NewNotifier(mgr))` 静默改坏投递：`buildSubagentRunner` 让每个子 `agent.New` 共用同一个 `*hooks.Registry`，子的 `Prompt` 也跑 `ApplyPrePrompt`——兄弟卡片的完成通知被抽进子会话记录，父会话永远看不到。
- **Why**: registry 按设计父子共享（pre_tool deny / post_tool audit 必须覆盖 subagent 调用）；子 spawn 时读到「全部已注册」，注册顺序无法只作用于父。
- **Fix**: `hooks.Registry.CloneWithout(exclude)` + 惰性 `hooksFn`（每次 spawn `hooksReg.CloneWithout(bgNotifier)`）。Notifier DRAIN，TUI 唤醒 PEEK（`PendingNotices`），一语义一消费者。卡 c_bickfj。
- **Lesson**: 注册 hook = 广播给所有共享 registry 的 agent；父专属 hook 必须在子边界显式排除，且要惰性——registry 在子工厂建好之后还在长。
- **Refs**: `internal/hooks/registry.go:CloneWithout`, `internal/subagent/notifier.go`, `cmd/seek/main.go` (`subagentRunnerOpts.hooksFn`), `docs/prd/feature-orchestration.md` §4.1 D2
