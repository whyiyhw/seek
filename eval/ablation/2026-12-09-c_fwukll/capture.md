# 抓包配方与读数：c_fwukll 的每请求前缀字节差（2026-12-09）

本卡（S1a+S1b+S2：退役 `references` + `lspclient` + `schedule_wakeup`）的
「每请求前缀字节差」证据。两份读数是**同一配方**在删除前/后各跑一次，二进制
分别是 `main`（`e02fda21`，22 件工具）与本分支（同 commit + 三处删除，20 件）。

## 配方

一次性本地假端点，不发真 API、不写 `~/.seek`：

```bash
# 1) 造二进制（工作树里那条命令是 go build -o <tmp>/seek ./cmd/seek）
go build -o /tmp/seek-after ./cmd/seek        # 本分支
git archive main | tar -x -C /tmp/seek-main && ( cd /tmp/seek-main && go build -o /tmp/seek-main ./cmd/seek )

# 2) 逐个抓一次请求体，落 JSON（脚本见同目录 cap_run.sh + c_fwukll_capture.py）
bash eval/ablation/2026-12-09-c_fwukll/cap_run.sh /tmp/seek-main /tmp/cap_before.json 18771
bash eval/ablation/2026-12-09-c_fwukll/cap_run.sh /tmp/seek-after /tmp/cap_after.json  18772
```

`cap_run.sh` 的形态（细节在同目录脚本里）：

- `c_fwukll_capture.py` 起一个 `http.server`，把每个 POST body 的
  `tools` JSON 序列化长度、`tools` 件数、系统消息长度、整个 body 长度写成数组；
- seek 以 `-p hi -yolo -no-save -no-cron-tick -no-project-md`、`--provider compatible`
  指向该端口跑**一轮**，`SEEK_HOME` 指到临时目录、`env -i` 清空环境，
  所以既不会碰到真 `~/.seek`，也不受本机配置影响；
- 打印 `tools_n / tools_bytes / system_bytes / body_bytes / names`。

**口径**：这里是「一次请求的静态前缀」（工具 schema+description + 系统提示），
不含对话历史；历史随用例变化，不在本卡的可比对范围内（那是 `compare.md` 的
token/花费折算要做的事）。

## 读数（2026-12-09，本卡改动的删除前/后）

| 量 | 删除前（`main` e02fda21） | 删除后（本分支） | 差 |
|---|---|---|---|
| 工具件数 | 22 | 20 | −2 |
| 工具 schema+description | 33,744 B | 31,304 B | **−2,440 B** |
| 系统提示（含 `sysprompt` `rootTpl`） | 12,829 B | 12,122 B | −707 B |
| 整请求 body | 47,054 B | 43,889 B | **−3,165 B** |

- 工具侧 −2,440 B 与审计预估吻合：`references` 1,168 B + `schedule_wakeup`
  1,237 B = 2,405 B（实差 2,440，含序列化分隔符与排序差异）。
- 系统提示侧 −707 B = `rootTpl` 里那一行 `references` 清单项（含换行与
  缩进），审计记该行「本身 713 B」，量的是行字节、这里量的是整段
  system 消息的差，两者口径差 6 B 可以接受。
- 能进系统的两条校验：`GET /` 探活（脚本里用 `curl -s -o /dev/null`）与
  `tools_names` 列表——前后两次名字集合只少了 `references` / `schedule_wakeup`，
  其余 20 件一致，证明这条差不是别的 flag 造成的。

## 复核（2026-12-09 当日重跑，两次读数逐字节复现）

```
bash cap_run.sh /tmp/seek-main /tmp/cap_before_recheck.json 18978
  requests: 1 · tools_n: 22 · tools_bytes: 33744 · system_bytes: 12829 · body_bytes: 47054
bash cap_run.sh /tmp/seek-after /tmp/cap_after_recheck.json 18977
  requests: 1 · tools_n: 20 · tools_bytes: 31304 · system_bytes: 12122 · body_bytes: 43889
```

两次重跑的四个数字与上表逐位相同，说明该差是**结构性**的（工具表静态拼接），
不是采样噪声。

## 与「花费变化」的分工

前缀字节省 3,165 B/请求，但 eval 三个臂的实测花费（`compare.md`）是
**92.8%**（1/3 基线 $0.1073 → 本分支 $0.0996，20 例各自取中位再求和）——
省下的字节大头落在缓存命中（命中价 1/50），所以「扣除缓存后的实际省幅」
远小于前缀比例。两份读数都在 `compare.md` 里，别把这两个口径混读。

## 文件

- `cap_before.json` / `cap_after.json`：本表两次原始读数（入库）。
- `c_fwukll_capture.py` / `cap_run.sh`：抓包配方本体。
- `run-after.sh`：after 臂的 eval 跑法（`eval/run.sh --lane ablation`）。
- `compare.py` / `compare.md`：与 1/3 基线的逐例 pass/花费对照。
- `paired-probe.sh` / `paired-probe/`：三个分歧用例在 after/main **两个二进制**上
  交错 3 轮的对跑（分离「删除导致」与「用例本身抖」）。
