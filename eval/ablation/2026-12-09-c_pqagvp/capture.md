# 每请求前缀字节：c_pqagvp 的 schema 字节配方实测（2026-12-09）

本卡（memorytool 5 件 + skillinstall 2 件的 description/schema 说明文字压缩）
的「两包合计每请求字节下降 ≥30%」证据。两份读数**同一配方**，二进制分别是
`dc9f2d6f`（本分支的基线，main 同一 commit）与本分支（同 commit + 本卡改动）。

## 配方

沿用 1/3 卡（c_fwukll）的抓包配方，另加一个「按工具名拆字节」的读数器——
审计 §2.1 的口径是「schema B + desc B」（`len(Schema())+len(Description())`），
而线上请求体里两者是被 `function` 包裹后一起序列化的，所以要同时给出
**审计口径**（`go test -overlay` 虚拟挂载，工作树零落地）与**线上口径**
（真实请求体逐个工具对象 `json.dumps(separators=(",",":"))` 的长度）。

```bash
# 审计口径（§1.4 末尾的配方原样复用；overlay 的 Replace 目标指到本目录的
# zz_audit_test.go.src —— 虚拟挂载，工作树零落地）
d=eval/ablation/2026-12-09-c_pqagvp
printf '{"Replace":{"%s/internal/tools/zz_audit_test.go":"%s/zz_audit_test.go.src"}}' "$PWD" "$d" > /tmp/audit-overlay.json
go test -overlay=/tmp/audit-overlay.json ./internal/tools -run TestZZSchemaAudit -v | grep AUDIT

# 线上口径（一次性本地假端点，不发真 API、不写 ~/.seek）
bash $d/cap_run_full.sh <before-binary> /tmp/capfull-before.json 18901
bash $d/cap_run_full.sh <after-binary>  /tmp/capfull-after.json  18902
# cap_full.py 把每个 POST body 的 tools 数组原样落盘；读数器按工具名取
# len(json.dumps(tool_obj, separators=(",",":")))，与 eval/ablation/2026-12-09-c_fwukll/
# c_fwukll_capture.py 的 tools_bytes 口径相同。逐工具属性集对照用同目录
# zz_wire_test.go.src 的读法（properties/required/additionalProperties 集合相等断言）。
# 原始两行读数入库：cap_before.json / cap_after.json。
```

两个二进制都用 `-memory rw` 的**默认挂载**（`-p hi -yolo -no-save -no-cron-tick
-no-project-md`，`SEEK_AUTO_DISTILL=0` 让 `memory_observe` 不挂——`env -i` 干净
HOME 里也没有 `providers.memory` 凭证，它本来就不挂）。注意 `-tools` 白名单
**不挂**：本卡要量的是「两包在默认注册表里的字节」，套了白名单就量不到。

## 审计口径（§2.1 的 schema B / desc B，`go test -overlay`）

| 工具 | schema B 前 → 后 | desc B 前 → 后 | 合计 前 → 后 |
|---|---|---|---|
| `memory_recall` | 508 → 367 | 558 → 391 | 1,066 → 758 |
| `memory_remember` | 888 → 603 | 1,004 → 456 | 1,892 → 1,059 |
| `memory_archive` | 393 → 373 | 803 → 342 | 1,196 → 715 |
| `memory_amend` | 415 → 394 | 531 → 316 | 946 → 710 |
| `memory_observe` | 737 → 603 | 987 → 424 | 1,724 → 1,027 |
| **memorytool 小计** | **2,941 → 2,340** | **3,883 → 1,929** | **6,824 → 4,269（−37.4%）** |
| `skill_fetch` | 982 → 690 | 359 → 349 | 1,341 → 1,039 |
| `skill_commit` | 1,553 → 989 | 444 → 374 | 1,997 → 1,363 |
| **skillinstall 小计** | **2,535 → 1,679** | **803 → 723** | **3,338 → 2,402（−28.0%）** |
| **两包合计** | **5,476 → 4,019** | **4,686 → 2,652** | **10,162 → 6,671（−34.4%）** |

前五个数字与审计 §2.1 逐位相同（6,824 / 3,338），说明配方没漂。**合计
−34.4% ≥ 30%**，验收线过。逐包看，memorytool −37.4% 达标，skillinstall
−28.0% 差一点——合计算法（审计口径）达标，线上口径见下。

## 线上口径（真实请求体里逐工具对象的字节）

| 工具 | 前 | 后 | 差 |
|---|---|---|---|
| `memory_recall` | 1,118 | 804 | −314 |
| `memory_remember` | 1,943 | 1,088 | −855 |
| `memory_archive` | 1,256 | 764 | −492 |
| `memory_amend` | 991 | 746 | −245 |
| `skill_fetch` | 1,297 | 1,062 | −235 |
| `skill_commit` | 1,931 | 1,355 | −576 |
| **memorytool 挂载 4 件** | **5,308** | **3,402** | **−35.9%** |
| **skillinstall 2 件** | **3,228** | **2,417** | **−25.1%** |
| **两包合计** | **8,536** | **5,819** | **−31.8%** |

（`memory_observe` 不在默认挂载集里，所以线上口径是 4 件；§1.4 的审计口径
算 5 件。对比读数时别看错分母。）

- 线上口径两包合计 **−31.8%**，也过 30% 线。
- 整包 `tools` 数组 31,283 → 28,566 B（−2,717 B）；整请求 body 43,889 →
  41,175 B（−2,714 B，与 c_fwukll 的 43,889 同基线，说明只差本卡的字节）。
- 两次读数的工具件数都是 20，且逐个工具的 `properties` / `required` /
  `additionalProperties` 集合**逐字相同**（读器里断言过：0 处差异）——
  证明这一刀只动了说明文字，没删参数、没改类型、没改必填。

## 两包合计没到 30% 时的取舍

按审计口径 −34.4%、线上口径 −31.8%，两条都过 30%，**没有需要取舍的情形**。
技能包（−28.0% 审计 / −25.1% 线上）之所以更低，是因为它原本就只有 803 B
的 description（3,338 B 里 2,535 B 是 schema），schema 里的说明文字本就比
memorytool 紧凑；把 `scope` 的「ASK THE USER FIRST」等硬性语义全部保留后，
可再压的空间只剩排版（多行对象 → 单行）。**没有为凑数字删掉任何一条语义。**

## 复核

两条口径都在本卡返工轮（2026-12-09，卡 c_pqagvp 第 1 次返工）**重跑过一遍**，
二进制用同一种方式现出（`git archive` before / 工作树 after，都 `go build ./cmd/seek`），
审计口径用 `go test -overlay` 虚拟挂载、线上口径用 `cap_run_full.sh`。读数与下表
逐位相同（`cap_before.json` / `cap_after.json` 与重跑的落盘文件 `cmp` 全等）。

```
# 审计口径
AUDIT memorytool    SCHEMA= 2340 DESC= 1929 TOTAL= 4269
AUDIT skillinstall  SCHEMA= 1679 DESC=  723 TOTAL= 2402

# 线上口径
memorytool mounted 4  5308 -> 3402 (-35.9%)
skillinstall          3228 -> 2417 (-25.1%)
two packages          8536 -> 5819 (-31.8%)
tools array          31283 -> 28566
request body         43889 -> 41175
```

## 与「花费变化」的分工

前缀字节省 2,714 B/请求，但 eval 两臂的实测花费是 **79.7%**（`compare.md`，
before $0.1028 → after $0.0820，20 例逐例中位再求和）——省下的字节大头落在
缓存命中（命中价 1/50），所以字节差与花费差不是同一个口径，别混读。
