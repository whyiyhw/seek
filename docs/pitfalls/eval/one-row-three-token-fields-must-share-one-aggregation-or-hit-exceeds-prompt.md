### 同一行的三个 token 字段必须同一聚合口径 —— 否则链式用例「命中 > prompt」，消融总账被拉偏
- **Saw**: 复算 2026-11-18 消融 JSONL，`glm-lane-contract`、`session-id-contract` 两行 `cache_hit_tokens` 大于 `prompt_tokens`（未命中为负）；这两行一扣，「裸核省 43%」变成约 27%。
- **Why**: `eval/run.sh` 取 prompt/completion 用 `.[0]`（首个 `agent_end`，只含链上第一次调用），取 hit 用 `max`（末个）。runner 的 fresh → `-resume` 链上每个 `agent_end` 都是会话至今的累计（见同目录「`agent_end` 的 token 是会话至今累计」条），三个字段取了链上不同的点，拼成一行不存在的账。错的是取首段的那两项——取末段的 hit 才是对的。
- **Fix**: 三项统一走 `billed_tokens`：同一 session 的 `agent_end` 取末段累计，不同 session / 无 session_id 的调用相加（card c_bf4q4x）。`ablate.sh` 另把「命中 > prompt」的行排出 TOTAL 并点名，防同类 bug 再混进总账。
- **Lesson**: 为一个字段改聚合方式时，要检查同一行的兄弟字段是否还同口径；派生量（miss = prompt − hit）一旦为负，就是口径不一致，不是数据。反面教材也是本条：重派前「三项都对全部 `agent_end` 求和」同样让三个字段同口径、症状消失、自测全绿，却把历史重复记账——症状消失不等于账对了。
- **Refs**: `eval/run.sh`（`billed_tokens`）、`eval/ablate.sh`（`why`/`anomalous`）、`scripts/eval-ablate-test.sh` ①b、card c_bf4q4x
