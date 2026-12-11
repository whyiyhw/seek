<!-- pitfalls-absorbed: original-section: tooling -->
### [已吸收] 新验收脚本忘了登记 selftest.sh → 验证车道拒跑、整卡 unverified 停人审（已机制化：登记制→发现制）
- **Saw**: 两张卡（c_6py7gh、c_zcygo2）的验证车道拒跑新验收脚本——don't-ask 白名单只放行 `bash scripts/selftest.sh:*`，直接 `bash scripts/<新脚本>` 不在名单，也未登记进 selftest.sh 的 `target_of`/`ALL_NAMES`——整卡 unverified 停人审。
- **Why**: 覆盖寄托在「写完脚本的会话记得回另一文件加两行登记」。
- **Fix**: selftest.sh 改发现制（c_aqbdaz）：名单 = `scripts/*.sh` 基名全量 − 显式排除表（逐项注理由）；自带自测 flag 的经 `dispatch_args` 字面量臂传参（kernel-deps → `--self-test`）。参数仍禁构造路径——只与 glob 派生基名比对，含 `/` 或 `..` 先拒；c_ck6djl 边界（禁通配、防 /tmp 穿越）保留。
- **Lesson**: 依赖「作者记得补第二步」的机制必在第一步自以为完成时漏——默认值倒过来：新工件默认被覆盖、不适宜的显式排除注理由。
- **Refs**: `scripts/selftest.sh` 头注释，butler `docs/mechanisms.md` selftest 行，`scripts/eval-trend-test.sh`
- **已吸收**: 标题主语「忘了登记 ⇒ 车道拒跑」已不可达——selftest.sh 自 c_aqbdaz 起是发现制（名单 = `scripts/*.sh` 基名全量 − 显式排除表），新脚本**默认**被覆盖，没有第二步要记（`scripts/selftest.sh` 头注释即现行口径）。跟着本条做会去找 `target_of`/`ALL_NAMES` 这两个已不存在的登记点。留存只为 Lesson「默认值倒过来：新工件默认被覆盖，不适宜的显式排除并注理由」。
