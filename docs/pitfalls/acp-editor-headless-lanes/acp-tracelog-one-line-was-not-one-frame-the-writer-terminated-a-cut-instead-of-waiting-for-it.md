### SEEK_ACP_LOG 的一行曾不是一帧——写端把切开的帧当独立行落盘，逐行解析恰好丢掉最大的几帧
- **Saw**: 两处同根症状。① c_n4p44k 判 `session/load` 没跑：它的请求与 `modes` 应答整条不见；② c_jisow4 的 172 MB 生产日志里 164 个入站片段 `json.loads` 失败（26%，轮转文件实测 33%/54%），`initialize` 被切在 `…{"protoco"`（64 B 处）——专为 debug 握手而开的日志读不出握手。
- **Why**: `TraceLog.write` 前缀的是 **write(2) 块**而不是帧。stdin 的读不按帧对齐，旧实现遇到不带 `\n` 的块也立刻带前缀落盘、续行自成一行，一帧 JSON 于是跨多行；逐行 `json.loads` 只在「帧恰好一次读完」时成功——最大的帧（带 modes 的应答、initialize 的参数）最先碎。
- **Fix**: 写端按流装行（`internal/acp/tracelog.go`）：`<<` / `>>` 各自缓冲到下一个 `\n` 才渲染成一行，一次 write(2) 落盘、pid+时间戳前缀不变；`Close` flush 残留，空写仍打一行（无帧也看得出进程活着）。回放同一轮真 Paseo 0.22.4（6 进程并发同文件）：入站失败率 7.2%→0。
- **Lesson**: 「日志的行是帧」是对消费方的承诺，只能由写端兑现——消费侧补重组器是债，不是修复。写端对齐后**旧日志**仍要按 `(pid, 方向)` 重组，`docs/evidence/*/scripts` 的重组器别删。
- **Refs**: `internal/acp/tracelog.go`,`internal/acp/tracelog_test.go:TestTraceLog_SplitFrameIsOneParsableLine`,`docs/guide-zed.md` §6,`docs/evidence/c_jisow4/evidence.md`
