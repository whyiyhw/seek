### 无头验收的假绿四形态——驱动自己的「就绪/断言」判定失效时，绿证据等于没证据
- **Saw**（四条，`scripts/web-*-headless.mjs` 家族）：
  1. **截图没滚到底**：富会话镜头停在开头（390px 只拍到开头就「已到末尾」），待审折行无证据，却 exit 0、`nav_errors=0`。
  2. **就绪谓词等旧类名**：历史改 `histTurn`（`.msg`/`.tcall`）后驱动仍等已删的 `.smsg`/`.ttree .tnode`，8s 超时照样拍照，`nav_errors=4` 不进退出码。
  3. **轮询谓词写成 async**：`until` 条件 `!pred(snap)` 收到 Promise 恒真，首次即退出，「发送触发 /resume」从未实测。
  4. **断言看状态不看 DOM**：审计上翻期新行只进 `hkRows` 不入 DOM，景 5 断言 `hkRows` 却绿——「数据到了」冒充「画出来了」。
- **Why**: 判定权在驱动自己手上，出错时静默报绿：①`#hist` 内层滚动盒打开在顶部，`chat-rich` 只等 `.tdetail` 展开（懒建还拉大 `scrollHeight`）从没动 `scrollTop`；②换类名没 grep 驱动且超时软失败；③JS `!!promise` 恒真无报错；④状态层与渲染层分离。
- **Fix**: ①内层滚动盒先滚再展开，显式 `scrollTop = scrollHeight` 并回读 `at-bottom`，否则抛 `navError`；②换类名 grep 全部驱动，`nav_errors`/`capture_failures` 非 0 计退出码；③异步谓词走 `untilEv`（真 `await`）并做反证（撤修复必红）；④渲染断言落 DOM（`rendered` 计数 + 末行文本）。
- **Lesson**: exit 0 只证明快门响了，不证明框里是待审内容；每条断言配「改坏被测行为必须红」的反证，否则只安静地绿。
- **Refs**: `scripts/web-page-review-headless.mjs`（`navigate` chat-rich）、`scripts/web-sessions-headless.mjs`（`until`/`untilEv`、景 L）、`scripts/web-hooksaudit-headless.mjs`（景 5）、`internal/controlplane/webfrontend.html`（`#hist` / `hkRender`）
