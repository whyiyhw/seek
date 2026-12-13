### 侧栏图标轨的 .lbl 规则把全页按钮文字都藏了
- **Saw**: 手机宽（侧栏默认收成图标轨）下，审批卡按钮只剩图标：「允许 / 总是允许」只差一个勾，设置里的主题钮、目录「上一级」也没有文字。桌面上手动收起侧栏后同样如此。
- **Why**: `body.side-rail :is(…, .lbl, …) { display: none }`（以及收起过渡的 `body.side-fading` 那条）本意只管侧栏，但 `.lbl` 是 `setBtn()` 给所有图标按钮加的通用类名，规则挂在 body 上，于是一并作用到侧栏外的按钮。
- **Fix**: 两条规则都改成 `#side .lbl`；审批卡四个按钮在 ≤480px 下排成 2×2 并且不折字（c_x56oce）。`TestWeb_PageRailHidesOnlySidebarLabels` 禁止裸 `.lbl` 再写回去。
- **Lesson**: 挂在 body 状态类上的隐藏规则，选择器里只能出现区域内的 id，或者用区域 id 做前缀；共享的组件类（`.lbl`、`.ic`）必须带区域前缀。验收截图要覆盖侧栏收起状态下的浮层（审批卡、设置）。
- **Refs**: `internal/controlplane/webfrontend.html` 中的 `.side-rail` 规则块与 `setBtn()`。
