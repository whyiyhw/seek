### 清了草稿不同步作废 menuCtx，同款草稿再打一次弹层不再开
- **Saw**: 目录浏览器「选这个目录」清空输入框并发送 /bind 后，再输入同样的 `/bind` 草稿，候选弹层不再出现（换一个字再删回来就能开）。
- **Why**: `updateMenu` 的「上下文未变」短路防 Esc 关层后 keyup 复弹，`closeMenu` **特意不重置** `menuCtx`（保的就是这个闸）；程序化清空 `input.value` 不触发 input 事件，menuCtx 停在已关弹层的上下文，重打时 ctx 相等→误判「弹层已开」。
- **Fix**: 凡代码清空/改写草稿处，同帧手动 `menuCtx = ''` 作废上下文闸（c_heffj3 的选这个目录 handler，webfrontend.html）；注释写明与 Esc 闸的两难拆法。
- **Lesson**: ctx 相等短路是「关了的层装作还开着」的隐式前提——任何绕过键盘输入改草稿的路径都要同步作废它；加程序化改草稿入口时先想到这条。
- **Refs**: `internal/controlplane/webfrontend.html`（`menuCtx` 注释、`pickBtn` click handler）；发现于 c_heffj3 无头 E2E 景 6。
