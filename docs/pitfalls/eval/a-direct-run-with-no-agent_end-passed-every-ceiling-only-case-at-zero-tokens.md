### 直调 seek 一个 `agent_end` 都没有，只设上界的用例照样记 0 token 的 PASS
- **Saw**: 瘦身臂 `-tools` 点了 `-json` 车道不挂载的 `agent` → seek 启动即 exit 2，`read-tail-fact` 行却是 `pass:true`、prompt 0、`final_text` 空（judge 遇空文本跳过）。
- **Why**: 多数 expect 只有 `max_*`，全 0 满足一切上界；直调路径不收 exit code。额度耗尽同理，会静默拉低消融成本比。
- **Fix**: `eval/run.sh` 直调路径 `agent_ends==0` 记 `agent_ends: no run`；runner 用例豁免（自绑界）。`scripts/eval-norun-floor-test.sh` 钉住。
- **Lesson**: 只有上界的判据，「什么都没发生」永远满足——给直调路径一个存在性下限。
