### ACP 新枚举值落地而枚举表没跟上——同批提交里的文档滞后，gofmt/vet 都看不见
- **Saw**: 加 `FrameStopInjected` 的提交写了 §5.8 新帧，却没动 §4.1 `stopReason` 表（仍写「五值」）和 §5 限制表；同批 `busy` 的注释写在 `anyBusy` 头上。gofmt/vet/测试全绿。
- **Why**: 常量与 prose 是两份真相，工具链只校验代码；「表列全没有」「注释归谁」只能靠人对照。
- **Fix**: c_c26s26 返工：§4.1 补 `injected` 行，§5 加「轮内输入」行，`busy`/`anyBusy` 注释归位。
- **Lesson**: 新增枚举成员时 grep 所有用字面量列举成员的地方（`.md` 与 `.go`）；写完注释块看下一行是不是对的 `func`。
- **Refs**: `docs/guide-zed.md` §4.1 / §5、`internal/acp/server.go:busy`、`internal/acp/stopreason.go`
