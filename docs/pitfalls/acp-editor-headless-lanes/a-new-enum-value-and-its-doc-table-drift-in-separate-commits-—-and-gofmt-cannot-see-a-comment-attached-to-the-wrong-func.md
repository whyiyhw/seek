### ACP 新枚举值落地而枚举表没跟上——同批提交里的文档滞后，gofmt/vet 都看不见

- **Saw**: 加 `FrameStopInjected` 的同一个提交写了 §5.8 讲新帧，却没动 §4.1 的 `stopReason` 表（仍写"五值"、没列 `injected`），§5 限制表也没指向 §5.8——两条都是卡面点名要补的。同一批里 `busy` 的文档注释被写在 `anyBusy` 正上方，于是 `busy` 反而没有注释、`anyBusy` 的首句是错的。四处全部 `gofmt`/`go vet` 净、测试全绿。
- **Why**: 常量与 prose 是两份真相，工具链只校验代码那一份；判据也不在编译器里——「表里列全了吗」「注释段落在谁头上」都只能靠人读写同一段时对照，而写代码时注意力在常量、写文档时注意力在叙事。
- **Fix**: c_c26s26 返工：§4.1 表补 `injected` 行 + 说明它与"每轮恰一条帧"不冲突；§5 限制表新增「轮内输入」行（含与 TUI `/steer` 的差别）；`busy`/`anyBusy` 注释与函数各自归位（`internal/acp/server.go`）。
- **Lesson**: 新增一个枚举成员时，把「谁在用字符串字面量列举这些成员」当成同一处改动的一部分去 grep（`.md` 与 `.go` 都算）；文档注释块的归属只能靠眼睛——写完一个块顺手看下一行是不是 `func`。
- **Refs**: `docs/guide-zed.md` §4.1 / §5、`internal/acp/server.go:busy`、`internal/acp/stopreason.go:FrameStopInjected`
