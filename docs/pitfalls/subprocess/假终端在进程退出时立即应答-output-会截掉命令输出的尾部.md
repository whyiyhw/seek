### 假终端在进程退出时立即应答 output 会截掉命令输出的尾部
- **Saw**: `TestACPTerminalE2E_DelegatedCommandCannotSeeClientCredentials` 只在 ubuntu-latest 偶发超时：prompt 秒回、无报错、终端序列完整，却等不到含标记的 completed bash 更新。
- **Why**: 「进程退出」不等于「输出已读完」。假客户端的 `done` 与 `drained` 是两个信号：`wait_for_exit` 在前者应答，agent 紧接着读 `terminal/output`，拿到的是当时缓冲；runner 被抢占时读协程晚一步（单 P 下 1130/1500，≥2 P 为 0）。真实客户端同理：协议把 output 定义为快照，paseo 0.22.4 在子进程 `exit` 事件上应答 wait、输出靠 `data` 事件追加，Node 不保证后者先到。
- **Fix**: 两侧都修。测试客户端在进程已退出时等 `drained` 再应答（上限 1s）；agent 在正常退出后重读 output 直到连续两次一致（间隔 20ms、预算 500ms、取消即停），被杀的命令不重读。
- **Lesson**: 偶发超时的测试，失败时必须打印它等的东西（此前只有子进程 stderr，分不清「没调工具」与「输出被截」）；复现不了 CI 的调度条件时，用故障注入（读协程晚 2ms）验证机制。
- **Refs**: `cmd/seek/acp_terminal.go` (`settleOutput`), `cmd/seek/acp_terminal_test.go` (`outputAfterExit`, `setOnReads`), `cmd/seek/acp_terminal_e2e_test.go` (`terminalE2EClient.dump`), `internal/acp/terminal.go` (`TerminalOutputTimeout`), 同族 `docs/pitfalls/subprocess/cron-run-lost-stdout-—-cmd-wait-before-the-pipe-reader-drained.md`
