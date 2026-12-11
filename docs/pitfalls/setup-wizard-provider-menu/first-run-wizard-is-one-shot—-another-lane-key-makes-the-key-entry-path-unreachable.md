### 首启向导一次性——任一车道已有 key 时，另一个车道缺 key 没有任何引导入口
- **Saw**: ① 有 DeepSeek key 时 `seek --provider=opendesign` 只报 `no OpenDesign API key — …` + exit 1，无向导，`seek auth` 只服务 opencode。② `seek --provider=opendesign < /dev/null`（cron/systemd）弹「opendesign has no credential — paste one now」，读到 EOF 报 `setup: aborted at key entry`；`printf '' | seek …` 反倒正确。
- **Why**: ① `run()` 闸 `*providerFlag == "" && shouldTriggerWizard()`，后者扫 `providerOptions` 全量 env + config，任一车道有凭证即 false；`buildProvider` 是终点错误。② `stdinIsTTY` 用 `stat.Mode()&os.ModeCharDevice != 0`，`/dev/null`、`NUL` 都是字符设备，PTY 与 /dev/null 无异。
- **Fix**（c_rg4nl2）：`missingKeyProvider` 只看目标车道 + 交互判据，复用 `promptAPIKey` + `config.SetKey`/`Save`；`seek auth <lane>` 可重入（`runAuthCommand`）；第 3–4 步抽 `verifyAndSaveKey(…, setDefault bool)`。`stdinIsTTY` 改 `isatty.IsTerminal || isatty.IsCygwinTerminal`（同 `hooks_trust.go`），`TestStdinIsTTY_DevNullIsNotATerminal` 钉 `os.DevNull`。
- **Lesson**: 空环境才触发的引导只有一次，判据按目标车道。交互 ≠ 字符设备，用 `isatty`；`/dev/zero`、`stdinIsPiped` 同坑（把 /dev/null 判成有管道输入）。`acp` / `goal` / `autopilot` 亦无人值守（`startupKeyPromptAllowed`）。
- **并入**（c_ftnfpp）: 「「有 TTY」不等于「stdin 是字符设备」——/dev/null 让无人值守启动停在一个没人能答的粘贴提示上」。
- **Refs**: `cmd/seek/setup.go`、`cmd/seek/auth.go`、`cmd/seek/main.go`、`internal/config/config.go`（`KeyFor`）
