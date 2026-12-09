### runner 用例把真 ~/.seek/config.json 拷进隔离 HOME：车道参数对它无效，非 deepseek 车道一律红
- **Saw**: `eval/run.sh --lane core`（opendesign 车道）里 7 例两轮全绿，`session-id-contract` 两轮全红（`agent_ends: want exact=2, got 0`、`nonzero_exits: want max=0, got 2`），0s 完成；`main` 二进制上逐字相同。
- **Why**: 该 case 的 `runner.sh` 只为 `-resume` 契约存在，它**不转发** `SEEK_EVAL_PROVIDER_ARGS`（`eval/lane-ablation.txt` 的注释早把三个 runner 用例标成 lane-invariant），还把真 `~/.seek/config.json` 拷进隔离 HOME——于是它跑的是**本机默认 provider**（opencode）。本机该订阅到月额度（`GoUsageLimitError, monthly`）后，两次调用都在第一轮 429，退出码非 2、零 `agent_end`，用例按 `exact_agent_ends` 判红。与代码无关：同形调用指到 opendesign 凭证后 fresh→resume 两跑 rc=0、各 1 个 `agent_end`、sid 相同。
- **Fix**: 不改 runner（这是 c_fwukll 的沙盒外项）；把失败原因与「main 二进制同样红」的对照行入库（`eval/ablation/2026-12-09-c_fwukll/lane-core/`），留主会话用真实 key 车道补跑或给 runner 加 lane 转发。
- **Lesson**: 一个「lane-invariant」的 runner 用例，只要它读的是**宿主机**配置，车道切换就保护不到它——非默认车道的额度/登录状态会直接变成红行。读红行先问：这条 runner 拿的是哪个 HOME、哪份 config。
- **Refs**: `eval/cases/session-id-contract/runner.sh`、`eval/lane-ablation.txt`、`eval/ablation/2026-12-09-c_fwukll/lane-core/README.md`
