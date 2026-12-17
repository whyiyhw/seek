### 把 div[role=button] 换成真按钮时，`.cur` 留在盒子上、`aria-current` 搬到按钮上——setCur 要分两个目标写

- **Saw**: `.sess-row` / `.ws-head` 退成纯布局盒、主操作换成真 `<button>`（c_3ygovq）之后，同一份"选中态"要落在两个元素上：CSS 的 `.sess-row.cur` / `.ws-head.cur`（左缘条 + 底色）和无头脚本都读外层盒，而 `aria-current` 按语义只能落在带 button 角色的那个元素。`markCur()` 原来按 `.sess-row` / `.ws-head` 查询，搬完就成了给裸 div 写 aria-current（读屏读不到）+ 给按钮写 .cur（CSS 不认）。
- **Why**: 容器退成壳的那一刻，"哪一行被选中"和"哪个控件被选中"分家了。原来同一元素承担两者，任何只改一个的搬法都有一半静默失效。
- **Fix**: `setCur(el, on)` 保留单写入点，内部 `const box = el.closest('.sess-row, .ws-head') || el`：`.cur` 写给盒子，`aria-current` 写给传进来的元素（mem-row / ag-row 本来就是按钮，`closest` 落回自己）。`markCur()` 改走 `.sess-open` / `.ws-name-btn`。测试断言钉 `closest(...)` 这一行 + 两条新查询，只钉 `classList.toggle('cur')` 会漏。
- **Lesson**: 语义拆分（role 从容器挪到控件）时，把"视觉态 / AT 态 / 查询锚点"三件事分别点名列出来——一个元素退成壳，附着其上的每条契约都要重新指定宿主，写进测试的应该是"宿主是谁"，不只是"谁在写"。
- **Refs**: `internal/controlplane/webfrontend.html` `setCur` / `markCur` / `buildSessRow` / `buildWsHead`；`webfrontend_test.go` a11yBaselineProblems ②；卡 c_3ygovq、c_jkyu7a
