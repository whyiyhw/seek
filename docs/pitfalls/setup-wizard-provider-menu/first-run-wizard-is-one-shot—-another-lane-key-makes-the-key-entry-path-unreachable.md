### 首启向导一次性——任一车道已有 key 时，另一个车道缺 key 没有任何引导入口
- **Saw**: 装了 DeepSeek key 的机器上 `seek --provider=opendesign` 缺 key 只有 `no OpenDesign API key — …` + exit 1；向导不再出现，`seek auth` 只服务 opencode。
- **Why**: 两处闸互锁：`run()` 的闸是 `*providerFlag == "" && shouldTriggerWizard()`；`shouldTriggerWizard` 扫 `providerOptions` 全量 env + config——**任意**车道有凭证就 return false；`buildProvider` 的 key 检查是终点错误。
- **Fix**: 卡 `c_rg4nl2`：新增 `missingKeyProvider`（只看**目标**车道 + 交互式判据），交互式缺 key 复用 `promptAPIKey` 并 `config.SetKey`/`Save`；`seek auth <lane>` 泛化为可重入入口（`runAuthCommand`）；第 3–4 步抽成 `verifyAndSaveKey(…, setDefault bool)`，向导独享 `default_provider` 填充。
- **Lesson**: 「只在空环境触发」的引导 = 只有一次机会；用户补第二个 provider 是常态，别把入口绑在「全局为空」上，判据要按**目标**车道而非全局面。「交互式」≠「有 TTY」：`acp` / `goal` / `autopilot` 同样无人值守（`startupKeyPromptAllowed`）。
- **Refs**: `cmd/seek/setup.go`、`cmd/seek/auth.go`、`cmd/seek/main.go`、`internal/config/config.go`（`KeyFor`）。
