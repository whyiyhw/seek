### 附属件没随宿主视图退场——hist退了翻页脚没退，上一个会话的尾标留在实时面底下

- **Saw**: 已绑定 + 新会话零消息，回实时面后空态 Hero 与输入框之间多一行「— 已到末尾 —」。截图只在 390 镜头拍到，像宽度差异。
- **Why**: `#hist-foot` 是 `#hist` 的附属：出场时一起亮，退场的两条路径 `viewLive` / `closePanes` 却只置 `sessMsgs.hidden`。看过任意会话再回实时面就留下，两个宽度都一样；桌面镜头干净只因它排在刷新后第一张。
- **Fix**: 两条退场路径同步 `sessFoot.hidden = true`；兜底 `body.chat-empty-on:not(.viewing) #hist-foot { display: none }`。钉：`TestWeb_PageHistFootExitsWithHist` + web-sessions 景 7b 读计算后的 display（c_qy37cr）。
- **Lesson**: 附属件的显隐要么从宿主派生，要么每条退场路径成对写并钉住。无头断言读 display / 几何，别读 textContent：hidden 容器里照样读得到、`.click()` 照点得动。「某宽度没有」先查镜头顺序。
- **Refs**: `internal/controlplane/webfrontend.html`（`viewLive` / `closePanes`）、`internal/controlplane/webfrontend_test.go`、`scripts/web-sessions-headless.mjs`（景 7b）；同段「空态会话头横穿侧栏」
