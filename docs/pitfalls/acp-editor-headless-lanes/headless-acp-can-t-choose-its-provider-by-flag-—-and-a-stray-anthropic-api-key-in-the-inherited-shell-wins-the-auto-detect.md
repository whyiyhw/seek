### Headless ACP can't choose its provider by flag — and a stray ANTHROPIC_API_KEY in the inherited shell wins the auto-detect
- **Saw**: 2026-11-13 paseo 无头冒烟：`seek acp --provider=deepseek` 被无视，daemon 继承的 `ANTHROPIC_API_KEY` 静默胜出，首轮跑 claude-sonnet-4。
- **Why**: `os.Args[1]=="acp"` 判车道，flag.Parse 停在首个位置参数；`buildProvider` 序 `--provider` → DeepSeek → Anthropic → … → `cfg.DefaultProvider`，故落到残留 key。
- **Fix**: paseo env 带 `DEEPSEEK_API_KEY`（或 `~/.seek/config.json` 经 `config.KeyFor`）；c_6thhqc 加 `SEEK_ACP_PROVIDER`/`SEEK_ACP_MODEL`（`internal/acp/headless.go`）+ `session/set_config_option` 换车道（c_vv2mde）。
- **Lesson**: 继承 env 不干净，冒烟验实际选了谁。
- **Refs**: `cmd/seek/main.go`（`flag.Parse` ≈782、`acpLane` ≈933、`buildProvider` ≈2763）, `internal/config/config.go:KeyFor`, `docs/prd/archive/feature-paseo-provider.md` §3.3, `docs/guide-zed.md` §5.1
