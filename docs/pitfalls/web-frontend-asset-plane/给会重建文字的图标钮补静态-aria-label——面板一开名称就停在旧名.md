### 给会重建文字的图标钮补静态 aria-label——面板一开名称就停在旧名
- **Saw**: 手机宽 / 桌面收起的图标轨里，读屏把侧栏底部五个入口钮念成无名按钮；截图与全部字符串钉照绿。只补静态 `aria-label` 后，面板开着时同一个钮又念「记忆」——它此刻是「回聊天」。
- **Why**: 图标轨用 `display:none` 摘 `#side .lbl`，文字连同可访问名称一起掉出可访问树；而 `setBtn()` 开面板时把钮重建成「聊天」，只换子节点、不碰属性，静态 `aria-label` 不跟着文字走。
- **Fix**: 五钮静态 `aria-label`（与 `.lbl` 同文），面板钮的两处改写走 `setPaneBtn()`（`setBtn` 之后同步 `aria-label`）；`sideNavNameProblems` 守名称、同文、改写路径三样（c_n6zir2）。
- **Lesson**: 给按钮补名称先问「文字有几条改写路径」——只补属性等于给动态按钮钉死一个名字。`display:none` 的文字不再是名称、截图和 DOM 字符串钉都看不见，只有读回可访问树（CDP `Accessibility.queryAXTree`）抓得住。
- **Refs**: `internal/controlplane/webfrontend.html` 的 `setPaneBtn()`；守卫 `internal/controlplane/webfrontend_a11yrail_test.go`；同栏前一轮「侧栏图标轨的 .lbl 规则把全页按钮文字都藏了」。
