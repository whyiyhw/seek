### 无头验收的假绿四形态——驱动自己的「就绪/断言」判定失效时，绿证据等于没证据
- **Saw**（四条，跨卡独立发现，验收入口都是同一个 `scripts/web-*-headless.mjs` 家族）：
  1. **截图没滚到底**：page-review 的富会话镜头连续多轮停在会话开头（390px 只拍到开头就「— 已到末尾 —」），而矩阵要查的表格/长行折行整轮无证据；退出码 0、`nav_errors=0`、`capture_failures=0`。
  2. **就绪谓词等旧类名**：W6-3 把历史改由 `histTurn` 渲染（`.msg`/`.tcall`），驱动还在等已被删除的 `.smsg`/`.ttree .tnode` —— 8 秒超时后照样拍照，`nav_errors=4` 只进 manifest 不进退出码。
  3. **轮询谓词写成 async**：`until(what, pred, ms)` 的循环条件是 `!pred(snapshot)`，谓词返回 Promise 恒真 → 第一次迭代就退出，`!!stB` 拿到的是 Promise 对象，「发送触发 /resume」这类断言从未测到行为。
  4. **断言看页面状态不看 DOM**：hooks 审计面板上翻期间新行只进 `hkRows` 不入 DOM，景 5 断言 `hkRows` 含 scroll-top 却绿 —— 「数据到了」冒充「画出来了」。
- **Why**: 这四条是同一个结构缺陷的四个出口：**驱动的判定权在驱动自己手上，而它出错时输出的是"成功"**。①截图取视口当前框住的一屏，`#hist` 是 `overflow-y:auto` 的内层滚动盒、页面打开时落在顶部，`chat-rich` 分支只等 `.tdetail` 展开就返回，从没动过 `scrollTop`——而 `.tdetail` 懒建，展开后 `scrollHeight` 变大，视口里可见内容反而更少。②换渲染载体时旧类名在驱动里没人 grep，超时是软失败。③JS 里 `!!promise` 恒真，且不报错。④状态字段与渲染是分离的两层，断言落在前者就看不见后者。
- **Fix**: 驱动侧四条硬规矩——内层滚动盒一律显式 `scrollTop = scrollHeight` 并回读成 `at-bottom`/`stuck-at-top`（非 `at-bottom` 当 navError 抛出，且**先滚后展开**，顺序反了等于滚到旧底）；换类名时 grep 所有盯旧类名的驱动，`nav_errors`/`capture_failures` 非 0 一律计入退出码；异步谓词走 `untilEv`（真正 `await pred()`），并做反向验证（撤掉页面修复，新断言必须全红）；渲染断言落 DOM（`rendered` 计数 + 末行文本），跳底前先钉「DOM 缺行」现场。
- **Lesson**: 「镜头拍齐」「exit 0」「nav_errors=0」只证明快门响了或没抛异常，不证明框里是待审的东西。无头验收的可信度下限由**驱动自己**设——所以要给每条断言配一次「把被测行为改坏，它必须红」的反向验证；不红的断言等于没有，而这类失效永远不报错，只安静地绿。
- **Refs**: `scripts/web-page-review-headless.mjs`（`navigate` 的 chat-rich 分支）、`scripts/web-sessions-headless.mjs`（`until`/`untilEv`、景 L）、`scripts/web-hooksaudit-headless.mjs`（景 5）、`internal/controlplane/webfrontend.html`（`#hist` / `hkRender`）
