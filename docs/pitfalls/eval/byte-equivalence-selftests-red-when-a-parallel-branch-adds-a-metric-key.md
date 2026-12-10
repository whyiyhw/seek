### Byte-equivalence selftests red when a PARALLEL branch adds a metric key — the vocabulary whitelist lives per-anchor, not globally
- **Saw**: ① `eval-lane-test`（锚 pre-E6 blob）合并 E3 分支后红：现侧多出 `"runner_assert_failures":0`。② 退役 `think_calls`（c_cs4dw6）后 `eval-ablate-test.sh` / `eval-lane-test.sh` 双红：锚侧历史行带 `"think_calls":0`，现侧没有。两次 run.sh 本身都正常，红在字节锚。
- **Why**: 两个自测把「无 flag 输出 ≡ 历史 blob」钉成字节级 cmp；metric 词汇表的任何变化——加键或删键——都改行的字节形状。白名单（norm 剥默认 0 值键、非 0 仍红）起初只写在 ablate、且只写了加键方向。
- **Fix**: 两处 norm 各补 `-e 's|,"<key>":0||g'` + 注记清单（键名 + 来源卡号），加键删键并列。
- **Lesson**: 动 metric 键的卡（工具退役是常见触发）：全仓 grep `s|,"<key>":0||g` 找出所有字节锚自测同步吸收；白名单注释若写着 "append-only extension" 即已过时。
- **Refs**: `scripts/eval-ablate-test.sh`（白名单首例，E3 c_c5wwey）、`scripts/eval-lane-test.sh`、`eval/run.sh` metrics 对象
