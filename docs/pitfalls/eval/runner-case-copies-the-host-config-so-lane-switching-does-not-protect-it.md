### runner 读真 ~/.seek/config，车道切换保护不到
- **Saw**: `--lane core`（opendesign）`session-id-contract` 两轮 `agent_ends=0`，main 同。
- **Why**: runner 不转发 `SEEK_EVAL_PROVIDER_ARGS` 且把真 config 拷进隔离 HOME → 跑默认 opencode（429）。
- **Fix**: `eval/tools/lane-auth-seed.sh` 从沙盒 `$SEEK_HOME` 播种 `config.json`（opencode 且无 `OPENCODE_API_KEY` 再播 `opencode-auth.json` 0600），不读真 `~/.seek`；五个自建 runner 转发车道参数。
- **Lesson**: 读宿主机 config 的用例不受车道切换保护；先问哪个 HOME、哪份 config。
- **Refs**: `eval/tools/lane-auth-seed.sh`
