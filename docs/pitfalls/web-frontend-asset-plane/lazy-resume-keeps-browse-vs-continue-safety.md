### 「浏览和接续不该是同一个点击」的安全理由，换 dsh 骨架后由懒 resume 保留——别把 /resume 挪回点击事件
- **Saw**: W6 前点会话行=只读浏览器，再点「继续此会话」才发 /resume。改 dsh 形态（点会话=进对话）后顺手做法是点行直接 `sendText('/resume '+sid)`——翻一眼历史就换掉进行中的对话，正是 webfrontend.html ~2844 注释防的事故。
- **Why**: 「看」零代价可取消，「切」是状态变更（/resume 换掉本 conv 绑定，上下文随之丢）。
- **Fix**: 懒 resume（W6-5 c_mo7quv）：点行只设 `viewSid` 渲进 #hist；真发消息时 `sendText → ensureContext` 先 POST `/resume <sid>`、等 /state 确认再发正文。新会话同理（`pendingFresh`，首条消息才 /new 或 /bind）。
- **Lesson**: 交互约束被产品形态推翻时，先找**安全实质**再用新机制保住——危险不在点击而在「无意图即切换」；把切换推迟到**不可逆的发出动作**。
- **Refs**: `internal/controlplane/webfrontend.html`（`ensureContext`、`viewSession`/`openSession`）、`scripts/web-sessions-headless.mjs`、`docs/notes-web-w6-dsh-shell.md` §0④。
