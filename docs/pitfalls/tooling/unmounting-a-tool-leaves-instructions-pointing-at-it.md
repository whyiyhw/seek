### 工具从注册表里卸了，指向它的指令还留着——减法的每一半都要一起切
- **Saw**: headless 车道（-p / -json / goal / rpc）把 ask_user/propose 从注册表移除后，同一个会话里仍有三处文本在指路：「Available tools」的 ask_user 描述块、plan-analyze 的模式提醒 "Call propose(problem, steps)…"、bash plan-analyze 拒绝提示的第 1 条 escape "call propose()"，外加 repeat-guard 第 8 次提醒与 guidance 的 failure-run 建议点名 ask_user。模型照做 → `unknown tool` + 带已知工具列表的打回，白丢一回合。
- **Why**: 字节开销在 schema（每请求付）和提示/提醒文本（在 system prompt 与每条 user 消息里）两个不同的地方；只量了前者的账，后者的调用面没人对账。指令与注册表是同一份额度的两个 consumer，缺一个 gate 就让两者漂移。
- **Fix**: 单点决定 `cmd/seek` 的 `mountsAskTools`（asktools_lane.go）→ 一个 `askTools` 布尔沿四个消费者下发（registry 挂载、sysprompt.Header.AskTools、agent.Config.AskTools（模式提醒）、bash/guidance/repeat-guard 的 WithAskTools）。With* 构造器默认 TRUE，只有 cmd/seek 按车道收窄；但 `agent.Config.AskTools` 是零值 false 的字段——TUI 的 RebuildAgent（/reset、/new）漏传过，之后 /plan 即被告知「无 picker」，现由 `TestAgentConfigsCarryAskTools` 源码守卫。
- **Lesson**: 卸载能力时先 grep 它的名字，数一遍「谁会告诉模型去用它」——注册表、系统提示、per-turn 提醒、拒绝提示、guidance/repeat-guard 这类注入语都是调用面。只改注册表＝省下每请求的 schema 字节，代价是每回合一发的 unknown tool；两半必须同一个 commit 落。
- **Refs**: `cmd/seek/asktools_lane.go`、`cmd/seek/asktools_mount_test.go`（wire 级断言 tools 数组 + 提示/提醒文本都不点名）、卡 c_agq2v4
