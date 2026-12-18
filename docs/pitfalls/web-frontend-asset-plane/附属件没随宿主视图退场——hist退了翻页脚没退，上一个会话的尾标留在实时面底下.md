### 附属件没随宿主视图退场——hist退了翻页脚没退，上一个会话的尾标留在实时面底下

- **Saw**: 已绑定 + 新会话零消息，回实时面后空态 Hero 与输入框之间多一行「— 已到末尾 —」。截图审查只在 390 手机宽镜头（12/26）拍到，桌面同态镜头（05/19）干净，像宽度差异。
- **Why**: `#hist-foot` 是 `#hist` 的附属（加载更多 / 已到末尾）：出场时两个一起亮，退场的两条路径 `viewLive` / `closePanes` 却都只置 `sessMsgs.hidden`。看过任意一条会话再回实时面，它的尾标（或点了没反应的「加载更多」）就留在直播列表底下，两个宽度都一样；桌面镜头干净只因它排在刷新后第一张，还没看过会话。
- **Fix**: 两条退场路径同步 `sessFoot.hidden = true`；兜底 `body.chat-empty-on:not(.viewing) #hist-foot { display: none }`。钉：`TestWeb_PageHistFootExitsWithHist`（两条退场函数体各含尾标退场、退场语句数相等、兜底带护栏）+ web-sessions 无头景 7b 读计算后的 display（c_qy37cr）。
- **Lesson**: 附属件的显隐要么从宿主派生，要么每条退场路径成对写并钉住——出场处成对、退场处落单是常见形状。无头断言读 display / 几何，别读 textContent 或「有没有按钮」：hidden 容器里照样读得到、`.click()` 照点得动。截图矩阵里「某宽度没有」先查镜头顺序，别急着归因宽度。
- **Refs**: `internal/controlplane/webfrontend.html`（`viewLive` / `closePanes`）、`internal/controlplane/webfrontend_test.go`（`TestWeb_PageHistFootExitsWithHist`）、`scripts/web-sessions-headless.mjs`（景 7b）；同段「空态会话头横穿侧栏」（空态类只看实时列表，按它写的规则要带 `:not(.viewing)`）
