### SEEK_ACP_LOG 的一行曾不是一帧——写端按 write(2) 块加前缀，切开的帧被拆成多行
- **Saw**: c_n4p44k 的 `session/load` 请求与 `modes` 应答整条不见；c_jisow4 的 172 MB 日志 26% 入站片段 `json.loads` 失败，`initialize` 被切在 `…{"protoco"`（64 B）。
- **Why**: `TraceLog.write` 前缀的是 **write(2) 块**不是帧：stdin 读不按帧对齐，旧实现遇不带 `\n` 的块也立刻落盘、续行自成一行，一帧 JSON 跨多行。
- **Fix**: 写端按流装行（`internal/acp/tracelog.go`）：`<<`/`>>` 各自缓冲到 `\n` 才渲染成一行，一次 write(2)、pid+时间戳前缀不变；`Close` flush 残留，空写仍打一行。真 Paseo 0.22.4 复测（12 pid）：入站失败 17.0%→0；旧日志仍按 `(pid, 方向)` 重组（`extract-frames.py`）。
- **Lesson**: 「一行一帧」只能由写端兑现；`<<`/`>>` 分开计数（c_zo7iao）。
- **Refs**: `internal/acp/tracelog.go`, `internal/acp/tracelog_test.go:TestTraceLog_SplitFrameIsOneParsableLine`, `docs/guide-zed.md` §6, `docs/evidence/c_jisow4/evidence.md`
