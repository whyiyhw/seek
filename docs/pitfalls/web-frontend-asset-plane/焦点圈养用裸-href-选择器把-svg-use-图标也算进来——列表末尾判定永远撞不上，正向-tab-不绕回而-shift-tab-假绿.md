### 焦点圈养用裸 `[href]` 选择器把 SVG `<use>` 图标也算进来——列表末尾判定永远撞不上，正向 Tab 不绕回，而 Shift+Tab 假绿
- **Saw**: 设置面板改成可编辑后，无头景 3c「Tab 在框内末尾绕回第一个可聚焦元素」红（`focus=` 空），同景 Shift+Tab 一条仍绿（2026-12-01，c_o4v4h7 返工第 1 轮）。
- **Why**: 名单是 `button:not(:disabled), input…, select…, textarea…, [href]`；裸 `[href]` 命中 SVG sprite 的 `<use href="#i-x">`（全页 25 处），不可聚焦却排在 `#set-body` 之后的最末，末尾元素不可能是 `document.activeElement`，「撞到末位就绕回」永不触发；Shift+Tab 判首位（`set-close` 在第一），故一侧失败一侧假绿。
- **Fix**: 收窄成 `a[href]`，注释写明为什么不许裸 `[href]`；无头景 3c 两条断言一起过（`webfrontend.html` `modalKeys`）。
- **Lesson**: 「可聚焦元素」选择器要按真正可聚焦来写——`[href]`、`[tabindex]` 会被 SVG/Sprite/装饰元素蹭上；首尾两侧的圈养断言必须成对看，单侧绿只代表那侧边界没被污染。
- **Refs**: `internal/controlplane/webfrontend.html`（`modalKeys`），`scripts/web-theme-headless.mjs` 景 3c
