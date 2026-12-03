### 首启向导一次性——任一车道已有 key 时，另一个车道缺 key 没有任何引导入口
- **Saw**: 装了 DeepSeek key 的机器上 `seek --provider=opendesign` 缺 key 只有一行 `no OpenDesign API key — …` + exit 1，没有任何粘贴入口；向导再也不出现，`seek auth` 只服务 opencode。
- **Why**: 两处闸各自成立却互相锁死：`run()` 的向导闸是 `*providerFlag == "" && shouldTriggerWizard()`，而 `shouldTriggerWizard` 对 `providerOptions` 全量扫 env + config —— **任意**一条车道有凭证就 return false。于是「带 --provider」与「已有其它 key」两个条件各自都足以永久关掉唯一的 key 录入路径；`buildProvider` 的 key 检查是终点错误，不是入口。
- **Fix**: 卡 `c_rg4nl2`：新增 `missingKeyProvider`（只看**目标**车道 + 交互式判据），交互式启动缺 key 就地复用 `promptAPIKey` 提示并 `config.SetKey`/`Save`，非交互车道保持原错误；`seek auth <lane>` 泛化为可重入入口（无参数打印每行道凭证来源表）；向导的第 3–4 步抽成 `verifyAndSaveKey(…, setDefault bool)`，向导独享 `default_provider` 填充。
- **Lesson**: 「只在空环境触发」的引导 = 只有一次机会。用户补第二个 provider 是常态，别把入口绑在「全局为空」这个最弱前提上；判据要按**目标**实体（这里：要启动的那条车道）而不是全局面。另外「交互式」不等于「有 TTY」：`acp` / `goal` / `autopilot` 在终端里也是无人值守，提示闸要按车道类别再收一道（`startupKeyPromptAllowed`）。
- **Refs**: `cmd/seek/setup.go`（`verifyAndSaveKey`/`shouldTriggerWizard`）、`cmd/seek/auth.go`（`missingKeyProvider`/`startupKeyPromptAllowed`/`runAuthCommand`）、`cmd/seek/main.go`、`internal/config/config.go`（`KeyFor`/`SetKey`）。
