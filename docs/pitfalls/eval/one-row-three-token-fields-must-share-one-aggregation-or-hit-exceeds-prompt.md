### 同一行的三个 token 字段必须同一聚合口径 —— 否则链式用例「命中 > prompt」，消融总账被拉偏
- **Saw**: 复算 2026-11-18 消融 JSONL，`glm-lane-contract`、`session-id-contract` 两行 `cache_hit_tokens` 大于 `prompt_tokens`（未命中为负）；这两行一扣，「裸核省 43%」变成约 27%。
- **Why**: `eval/run.sh` 取 prompt/completion 用 `.[0]`（首个 `agent_end` = fresh 冷启动），取 hit 用 `max`（为让 resume 腿的命中可见而改）。runner 链式两次调用时，三个字段来自不同调用，拼成一行不存在的账。
- **Fix**: 三项都对全部 `agent_end` 求和（每次调用各自计费，求和才是真账；单次调用的用例字节不变）。`ablate.sh` 另把「命中 > prompt」的行排出 TOTAL 并点名，防同类 bug 再混进总账。
- **Lesson**: 为一个字段改聚合方式时，要检查同一行的兄弟字段是否还同口径；派生量（miss = prompt − hit）一旦为负，就是口径不一致，不是数据。
- **Refs**: `eval/run.sh`（token 提取块）、`eval/ablate.sh`（`why`/`anomalous`）、`scripts/eval-ablate-test.sh` ①b、card c_bf4q4x
