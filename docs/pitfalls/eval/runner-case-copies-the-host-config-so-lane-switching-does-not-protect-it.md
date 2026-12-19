### runner 用例把真 ~/.seek/config.json 拷进隔离 HOME：车道参数对它无效，非 deepseek 车道一律红
- **Saw**: `eval/run.sh --lane core`（opendesign）7 例全绿，`session-id-contract` 两轮全红（`agent_ends: want exact=2, got 0`），0s 完成；`main` 二进制上逐字相同。
- **Why**: 其 `runner.sh` 不转发 `SEEK_EVAL_PROVIDER_ARGS`（`eval/lane-ablation.txt` 把三个 runner 用例标成 lane-invariant），又把真 config 拷进隔离 HOME——跑的是本机默认 provider（opencode），该订阅月额度耗尽，首轮 429。与代码无关：换 opendesign 凭证后 fresh→resume 两跑 rc=0。
- **Fix**: `eval/tools/lane-auth-seed.sh`（2026-12-19）：runner 覆写 `SEEK_HOME` 时从 run.sh 的**沙盒** `$SEEK_HOME` 播种 `config.json` +（opencode 车道且无 `OPENCODE_API_KEY`）`opencode-auth.json` 0600，绝不读真 `~/.seek`；`session-id-contract` / `print-deny-semantics` / `subagent-bg-resume` / `mcp-arm-runner` / `anchor-runner` 都转发 `${SEEK_EVAL_PROVIDER_ARGS-}` 并接入播种。原记录：不改 runner，失败原因与 main 对照入库 `eval/ablation/2026-12-09-c_fwukll/lane-core/`。
- **Lesson**: 读宿主机配置的「lane-invariant」用例不受车道切换保护；读红行先问它拿的是哪个 HOME、哪份 config。修时也别把真 `~/.seek` 拷进去——播种来源是沙盒 HOME。
- **Refs**: `eval/cases/session-id-contract/runner.sh`、`eval/tools/lane-auth-seed.sh`、`eval/README.md` §Provider lane、`scripts/eval-provider-test.sh` 腿 J–M
