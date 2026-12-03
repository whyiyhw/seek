### 无头车道要给模型 ErrDisabled（可执行指令），不是 ErrNoCallback（"程序错误"）
- **Saw**: 2026-11-23 paseo 驱动的 `seek acp` 会话，模型调 `ask_user` 得 `askuser: no callback registered (programming error)`，当用法错误重试；`-p`、`seek -rpc`、`goal`、`autopilot` 全同（坑 #1133 / FC-1）。
- **Why**: `askPolicy := askuser.New(askuser.ModeAsk)` 在分支前构造、全车道共用，只有 TUI 在 `tui.Run` 前 `SetAskFn`；`acpOptions` 无此字段——两种情形落进同一分支。
- **Fix**: 默认反转：出生即 `askuser.ModeDisabled`，TUI 入口显式 `SetMode(askuser.ModeAsk)`；无头车道拿 `ErrDisabled`（"interactive question not available in this mode — rephrase as a plain-text question in your reply"）。真二进制测试断言含 rephrase 且不含 `no callback registered`。
- **Lesson**: 两个错误值受众不同时默认站多数车道；给模型的错误必须可执行。
- **Refs**: `cmd/seek/main.go`（`askPolicy` 构造点 + TUI 接线）、`internal/askuser/askuser.go`（`ErrDisabled` / `ErrNoCallback`）、`cmd/seek/askuser_lane_test.go`、`docs/guide-zed.md` §5.3、`docs/pitfalls-triage.md` FC-1
