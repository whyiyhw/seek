### read 小文件整读吃掉了显式 limit——模型要 10 行拿到 150 行

- **Saw**: 12-18/19 真账 92 会话、1,115 次带 header 的 read：532 次（48%）返回行数 > 请求 limit（中位 4×，请 14–60 返 100–741）；超窗字节 3.56MB = 全部 read 输出 48%。每轮 `workflowReminder` 写 `limit≤50`，模型照传，小文件整份回来。
- **Why**: I2 小文件整读 `if whole { limit = 1<<30 }` 无视显式 limit，32 KiB 以下（多数 .md/.go）失效；schema 还把 "regardless of limit" 写成了契约。
- **Fix**: `whole` 仅 `limit` 未传时成立；显式 limit 遵守，截断带 TRUNCATED 且不 vouch write guard；schema/description/sysprompt/AGENTS.md/config 注释同步；`TestRead_SmallFileExplicitLimitIsHonored`、`TestWrite_SmallFilePartialReadDenied_Integration` 钉住，schema sha256 重钉。
- **Lesson**: 默认值快路径不能吃掉调用方显式参数，否则提示词里最具体那条指令（limit≤50）成空话；「返回行数 > 请求 limit」一句就能从 transcript 量出来。
- **Refs**: `internal/tools/read/read.go`, `read_improved_test.go`, `internal/sysprompt/sysprompt.go`
