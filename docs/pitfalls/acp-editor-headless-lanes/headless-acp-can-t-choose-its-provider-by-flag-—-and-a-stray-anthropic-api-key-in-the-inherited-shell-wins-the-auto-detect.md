### Headless ACP can't choose its provider by flag — and a stray ANTHROPIC_API_KEY in the inherited shell wins the auto-detect
- **Saw**: 2026-11-13 paseo 无头冒烟：`seek acp --provider=deepseek` 的 flag 被无视；daemon 继承的 `ANTHROPIC_API_KEY` 让自动探测静默选 Anthropic，首轮跑 claude-sonnet-4。
- **Why**: `seek acp` 以 `os.Args[1]=="acp"` 判车道，`flag.Parse` 在第一个位置参数停下，零 flag 消费；`buildProvider` 顺序 `--provider` → DeepSeek → Anthropic → … → `cfg.DefaultProvider`，flag 恒空即落到残留 key，无告警。
- **Fix**: 只能走 env/config——paseo provider 块 env 带 `DEEPSEEK_API_KEY`（或 `~/.seek/config.json`，`config.KeyFor` 可读）；c_6thhqc 加 `SEEK_ACP_PROVIDER`/`SEEK_ACP_MODEL`（`internal/acp/headless.go`）+ `session/set_config_option` 换车道（c_vv2mde）。
- **Lesson**: 无 flag 车道的启动姿态只能经 env/config；继承 env 不干净，冒烟验「实际选了谁」而非「进程活着」。
- **Refs**: `cmd/seek/main.go`（`flag.Parse` ≈782、`acpLane` ≈933、`buildProvider` ≈2763）, `internal/config/config.go:KeyFor`, `internal/acp/headless.go`, `docs/prd/archive/feature-paseo-provider.md` §3.3, `docs/guide-zed.md` §5.1
