### Enter 发送别自己再写一条——输入框 keydown 必须收口到 form.requestSubmit()
- **Saw**: c_7lsngm 的输入增强在 `#input` keydown 直接 `sendText(input.value.trim(), true)`；合 main 时 W2.2/W5 附件闸（`pendingAttachments()`）落在表单 submit，同一次 Enter 走另一路：附件不被等、失败项不提示、`/xxx` 后拼上 `@<path>`。
- **Why**: 「Enter 发送」在键事件与表单 submit 两层都成立，谁先写谁固化；业务闸在表单，两实现各自测试绿，只有附件+回车同用才分叉。
- **Fix**: keydown 只做 `ev.preventDefault()` + `form.requestSubmit()`（弹层开着先 `pick()`），提交逻辑只留 submit 一份；测试钉 `form.requestSubmit()` 与 `sendText(typed, true, ready)`。
- **Lesson**: 按键直接调业务函数前先问有无表单/按钮同款路径，有就派发同一事件（`requestSubmit()`/`click()`），闸只存一处；两侧都在的 handler 就是双路径信号。
- **Refs**: `internal/controlplane/webfrontend.html` `form.addEventListener('submit')` 与 `input.addEventListener('keydown')`；`internal/controlplane/webfrontend_test.go` `TestWeb_PageInputEnhancements`；`scripts/web-attach-headless.mjs`、`scripts/web-input-headless.mjs`
