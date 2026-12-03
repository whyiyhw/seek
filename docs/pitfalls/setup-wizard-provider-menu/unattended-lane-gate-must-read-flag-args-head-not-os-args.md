### 无人值守车道的判据要读 `flag.Args()[0]`，不是 `os.Args[1]`——标志在前时 argv[1] 是个 flag
- **Saw**: `seek --provider=opendesign goal run "c"` 与 `seek --provider=opendesign acp` 在真实 pty 里弹出了粘贴提示，而 `seek autopilot run …` 正常拒绝。同一个「acp / goal / autopilot 都是无人值守车道」的判据，三种写法两种漏。
- **Why**: `startupKeyPromptAllowed` 拿 `os.Args[1]` 认车道名。`seek goal run …` 恰好把 "goal" 放在 argv[1]，但 `seek --provider=X goal run …` 的 argv[1] 是 `--provider=X`，于是 switch 落空、返回 true。`flag.Parse` 在第一个非标志参数处停止，`flag.Args()` 留下的 `["goal","run","c"]` 才是同一份判据（`autopilotInvocation` 正是为这个陷阱写的）。
- **Fix**: 卡 `c_rg4nl2` 返工轮：`startupKeyPromptAllowed(..., verb string)` 的 verb 改由 `firstPositional(flag.Args())` 传入；`TestFirstPositional_FlagLedVerbLane` 钉住「标志在前时仍取到 "goal"」。
- **Lesson**: 凡是「按车道类别决定能不能阻塞」的闸，判据必须与 `flag.Parse` 用同一份剩余参数。`os.Args[1]` 只有在该车道**从不**带前置标志时才成立——而这个前提对一个真的 CLI 几乎总会被用户打破。
- **Refs**: `cmd/seek/auth.go`（`startupKeyPromptAllowed` / `firstPositional`）、`cmd/seek/autopilot_lane.go`（同款先例）、`cmd/seek/main.go` 的调用点。
