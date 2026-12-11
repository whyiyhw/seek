### eval 计费行三坑：`agent_end` 是会话累计、三字段须同口径、空跑行假 PASS
- **Saw**: ① resume 链 `agent_end` 读 7/14/21，求和多记 5.5×；② 取首段 prompt、末段 hit → hit>prompt；③ seek 启动即退仍记 0 token PASS。
- **Why**: `-resume` 经 `Tracker.SetBase` 回放 usage，`agent_end` 是存量；多数 expect 只有上界。
- **Fix**: `run.sh` `billed_tokens` 同 session 取末段、跨 session 相加；直调无 `agent_end` 判红（runner 豁免）。
- **Lesson**: 先分流量/存量；合成流钉不住对方语义，用真二进制×假端点；只有上界的判据要配存在性下限。
- **Refs**: `eval-ablate-test.sh` ④、`eval-norun-floor-test.sh`、c_bf4q4x
