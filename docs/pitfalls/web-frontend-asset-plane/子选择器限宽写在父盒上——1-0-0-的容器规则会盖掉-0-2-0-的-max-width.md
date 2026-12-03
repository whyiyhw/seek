### 子选择器限宽写在父盒上——(1,0,0) 的容器规则会盖掉 (0,2,0) 的 max-width

- **Saw**: W6-3 把气泡 `max-width: 80%` 写在 `.msg.user` 上，`webfrontend_test.go` 那条「`max-width: 768px` 在场」照旧绿；长气泡仍撑满 768——之上还有 `#list > *, #sess-msgs > * { width: 100%; max-width: 768px; }`。
- **Why**: `#list > *` 的 ID 在特异性第一列 (1,0,0)，`.msg.user` 是 (0,2,0)；容器规则的 width:100% 逐属性压过父盒的 80%——白写但页面照常渲染。移动端 `.msg.user { max-width: 94% }` 同因。
- **Fix**: 上限落到真正被限宽的元素 `.msg.user .bub { max-width: 80% }`（非直接子元素，容器规则不命中）；`.msg.user` 只管 align-items:flex-end，移动端改 `.msg.user .bub { max-width: 94% }`。`TestWeb_PageChatFlowW63` 三钉（c_ovly6d）。
- **Lesson**: 限宽写形状盒还是视觉元素，看容器规则特异性——ID 前缀的 `#list > *` / `#sess-msgs > *` 吞得掉任何类选择器的宽度；断言要钉到**承载该值的选择器**。
- **Refs**: `internal/controlplane/webfrontend.html`、`TestWeb_PageChatFlowW63`、`新类名是旧类名加前缀——旧的单类规则会静默命中新元素.md`
