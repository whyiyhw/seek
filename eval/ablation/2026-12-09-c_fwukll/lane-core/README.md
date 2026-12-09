# lane-core on the after binary（2026-12-09，c_fwukll 返工第 1 轮）

验收里「lane-core 全过」这一项，在沙盒里跑了 `eval/run.sh --lane core --rounds 2`
（after 二进制，opendesign 车道，`SEEK_EVAL_RESULTS_DIR` 指到 /tmp 后原样拷入）：

```
eval: 7 passed, 1 failed
```

7 例（`instruction-following` / `read-eof-blind` / `read-tail-fact` /
`read-whole-file` / `redundant-tool-calls` / `tool-args-hallucination` /
`serve-web-stream`）两轮全绿。唯一的红是 `session-id-contract`
（`agent_ends: want exact=2, got 0`、`nonzero_exits: want max=0, got 2`）。

## 为什么红，以及它和本卡无关

`session-id-contract` 的 `runner.sh` **不转发**车道参数（`lane-ablation.txt`
的注释点名三个 runner 用例是 lane-invariant，因此 `SEEK_EVAL_PROVIDER_ARGS`
在它那里不生效），它直接把真 `~/.seek/config.json` 拷进隔离 HOME。
本机该 config 的 `default_provider` 是 opencode，而 opencode 订阅本月已到
`GoUsageLimitError (monthly, resets in 9d 10h)` ——两次调用都在第一轮就被
429 打回，退出码非 2、零 `agent_end`。这是**凭证/额度**，不是代码。

两条独立证据说明删除没动这个契约：

1. **同一条用例在 `main` 二进制上同样红**（`main-session-id-contract.jsonl`：
   `agent_ends 0`、`nonzero_exits 2`），逐字相同的失败串；
2. **把 config 的 `default_provider` 指到 opendesign（同一个 key，隔离 HOME）后，
   after 二进制上 fresh → `-resume <sid>` 两跑都 rc=0，各 1 个 `agent_end`，
   sid 相同**（`20261209-201516-e16b985685706dc7`）。契约本身成立。

配方（隔离 HOME，不写真 `~/.seek`）：

```bash
d=$(mktemp -d)                       # 造一份 default_provider=opendesign 的 config
python3 - "$d" "$SEEK_EVAL_API_KEY" <<'PY'
import json,os,sys
d,key=sys.argv[1],sys.argv[2]
c=json.load(open(os.path.expanduser('~/.seek/config.json')))
c['default_provider']='opendesign'
c.setdefault('providers',{}).setdefault('opendesign',{})['api_key']=key
json.dump(c,open(d+'/config.json','w'))
PY
# 然后按 eval/cases/session-id-contract/runner.sh 的两步形态跑（SEEK_HOME=$d）
```

## 交接

「lane-core 全过」需要**真实 key 车道**把 `session-id-contract` 的 runner
补跑一遍（或修 runner 让它转发 `SEEK_EVAL_PROVIDER_ARGS`）——按性质属车道外，
交主会话/人。其余 7 例已绿，且都是行为断言型，删除未引入退化。

## 文件

- `2026-12-09-*.jsonl`：after 二进制 lane-core 2 轮原始行（含外围 aggregate 行）。
- `main-session-id-contract.jsonl`：`main` 二进制同名用例的红行（对照）。
