### reviewChoices 共享 2s git 超时在 Windows 并行测试下偶发返回空菜单
- **Saw**: Windows CI 里 `TestReviewChoices_WithChanges` 偶发 `reviewChoices returned empty`（耗时 2.95s），同提交重跑即绿。
- **Why**: 注释写「每条 git 2s 超时」，实际 4 次 git 调用共用一个 `WithTimeout(2s)`，且首条 `rev-parse` 失败/超时即返回 nil。Windows runner 高负载冷启动 `git.exe` 超 2s 即判空；前序慢命令也会吃掉后序预算。
- **Fix**: 每条 git 命令各自一个 `reviewGitTimeout`（5s）ctx（拆 `reviewChoicesWithTimeout` 供测试注入）；仅 `rev-parse` 失败返回 nil，后续失败只省略对应项、保留 `type-branch`；补超时回归测试。
- **Lesson**: 串行子进程共用短 ctx 会把冷启动抖动放大成整体判死；注释承诺每条超时就要按每条实现，首条探测给足冷启动余量。
- **Refs**: `internal/tui/commands.go` `reviewChoicesWithTimeout`; `internal/tui/commands_test.go` `TestReviewChoices_Timeout`; CI run 53224491643
