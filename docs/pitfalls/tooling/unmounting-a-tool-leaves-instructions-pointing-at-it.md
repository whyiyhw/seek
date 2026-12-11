### 工具从注册表里卸了，指向它的指令还留着——减法的每一半都要一起切
- **Saw**: headless 车道（-p / -json / goal / rpc）卸掉 ask_user/propose 后，仍有文本在指路：「Available tools」描述块、plan-analyze 提醒 "Call propose(…)"、bash 拒绝提示的 escape、repeat-guard 第 8 次提醒与 guidance 建议。模型照做 → `unknown tool`，白丢一回合。
- **Why**: 字节账只量了 schema，没对提示/提醒文本的调用面；指令与注册表是同一能力的两个 consumer，缺一个 gate 就漂移。
- **Fix**: `cmd/seek` 的 `mountsAskTools` 单点决定，一个 `askTools` 布尔下发四个消费者（registry、`sysprompt.Header.AskTools`、`agent.Config.AskTools`、bash/guidance/repeat-guard 的 `WithAskTools`）。`agent.Config.AskTools` 零值为 false——TUI `RebuildAgent`（/reset、/new）漏传过，现由 `TestAgentConfigsCarryAskTools` 守卫。
- **Lesson**: 卸能力先 grep 它的名字，数「谁会告诉模型去用它」：注册表、系统提示、per-turn 提醒、拒绝提示、注入语。两半同一 commit 落。
- **Refs**: `cmd/seek/asktools_lane.go`、`cmd/seek/asktools_mount_test.go`、卡 c_agq2v4
