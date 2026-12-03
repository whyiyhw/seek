### 无人值守车道的判据要读 `flag.Args()[0]`，不是 `os.Args[1]`——标志在前时 argv[1] 是个 flag
- **Saw**: `seek --provider=opendesign goal run "c"` 与 `seek --provider=opendesign acp` 在真实 pty 里弹了粘贴提示，`seek autopilot run …` 正常拒绝，`seek goal run …` 恰好没事——同一判据三种写法两种漏。
- **Why**: `startupKeyPromptAllowed` 拿 `os.Args[1]` 认车道名；`seek --provider=X goal run …` 的 argv[1] 是 `--provider=X`，switch 落空返回 true。`flag.Parse` 在第一个非标志参数停下，`flag.Args()` 的 `["goal","run","c"]` 才是同一份判据（`autopilotInvocation` 是同一先例）。
- **Fix**: `c_rg4nl2`：`startupKeyPromptAllowed(..., verb string)` 的 verb 改由 `firstPositional(flag.Args())` 传入；`TestFirstPositional_FlagLedVerbLane` 钉住标志在前的取词。
- **Lesson**: 「按车道决定能不能阻塞」的闸，判据必须与 `flag.Parse` 用同一份剩余参数——「车道从不带前置标志」对真 CLI 几乎总被打破。
- **Refs**: `cmd/seek/auth.go`（`startupKeyPromptAllowed` / `firstPositional`）、`cmd/seek/autopilot_lane.go`、`cmd/seek/main.go` 调用点。
