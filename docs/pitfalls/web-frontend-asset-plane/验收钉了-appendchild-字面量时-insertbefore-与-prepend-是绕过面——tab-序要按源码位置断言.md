### 静态断言只钉 `appendChild(...)` 字面量时，`insertBefore` / `prepend` 能让 DOM 序（= Tab 序）翻掉而断言照绿

- **Saw**: c_3ygovq 的嵌套控件守卫钉住「主按钮 + 操作组是同级」——按 `row.appendChild(open);` / `row.appendChild(acts);` 两条字面量各自存在就放行。可这两条谁先谁后、是否改用 `insertBefore(acts, open)` 把操作组挪到主按钮前面，守卫一句都不会红；而这两个构建器不带 CSS `order`，DOM 序就是视觉序与 Tab 序（caret → 工作区主按钮 → ＋；行主按钮 → 重命名 → 归档）。
- **Why**: `strings.Contains` 只证明"这行代码存在"，不证明它落在序列里的哪个位置。元素顺序这条契约活在两次 append 的**相对位置**上，字面量断言天生看不见它。
- **Fix**: 给两个构建器的断言加 `order` 字段，用 `strings.Index` 比较相邻两条 append 的先后；并显式拒绝同一容器上的 `.insertBefore` / `.prepend`（改序而不改字面量的唯一入口），顺带拒绝构建器里手写 `addEventListener('keydown'`。`TestWeb_A11yBaselineDetects` 各加一条回归样本（`row.insertBefore(acts, open)`、行上手写 keydown），证明新守卫会红。
- **Lesson**: 断言"形状"时先问一句"这条契约是存在性还是顺序性"。顺序性契约要按源码位置比，不能按出现次数；再列一遍能改变顺序而保留字面量的 API（`insertBefore` / `prepend` / CSS `order` / `replaceChildren` 重排），逐个拒绝或逐个覆盖。
- **Refs**: `internal/controlplane/webfrontend_test.go` `nestedInteractiveProblems`；`internal/controlplane/webfrontend.html` `buildSessRow` / `buildWsHead`；卡 c_3ygovq
