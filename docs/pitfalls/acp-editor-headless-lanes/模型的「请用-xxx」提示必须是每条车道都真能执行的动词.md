### 模型/agent 打印的「请用 /xxx」必须是每条车道都真能执行的动词
- **Saw**: c_bhoej5: Paseo 会话撞 `finish_reason=length`，in-band 说「use /compact to free context」；而 Paseo 的命令清单只装 skill，`/compact` 只在 TUI 存在（46 条 prompt 中以 `/` 开头 0 条）。
- **Why**: 文案在 `pkg/agent`，所有车道共用同一份字节；「slash 动词存不存在」却是车道属性（ACP 刻意只申报 skill）。
- **Fix**: ① ACP 把 `/compact` 认成内建 prompt 前缀（`acpBuiltinCommand`），命中即跑回合尾同一条 `compactNow`（同一 turn gate、不占模型回合），轮内到达则可见拒绝；② 共用文案不提任何 slash，测试逐字禁 `/`。
- **Lesson**: 「请用 X」是跨车道契约：要么每条车道都认这个词，要么只说所有车道都能做的动作。
- **Refs**: `pkg/agent/agent.go`, `cmd/seek/acp_compact_cmd.go`, `acp_commands.go`, `cmd/seek/main.go`
