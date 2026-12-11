### 焦点圈养用裸 `[href]` 选择器把 SVG `<use>` 图标也算进来——列表末尾判定永远撞不上，正向 Tab 不绕回，而 Shift+Tab 假绿
- **Saw**: 设置面板改可编辑后，无头景 3c「Tab 在框内末尾绕回第一个可聚焦元素」红（`focus=` 空），Shift+Tab 仍绿（2026-12-01，c_o4v4h7 返工第 1 轮）。
- **Why**: 名单 `button:not(:disabled), input…, select…, textarea…, [href]` 的裸 `[href]` 命中 SVG sprite 的 `<use href="#i-x">`（全页 25 处），不可聚焦却排在 `#set-body` 后的最末，末元素永不是 `document.activeElement`；Shift+Tab 判首位（`set-close`），故假绿。
- **Fix**: 收窄为 `a[href]` 并注释原因；3c 两条同过（`webfrontend.html` `modalKeys`）。
- **Lesson**: 可聚焦选择器按真可聚焦写（`[tabindex]` 同理）；首尾圈养断言成对看，单侧绿只说明那侧未污染。
- **Refs**: `internal/controlplane/webfrontend.html`，`scripts/web-theme-headless.mjs` 景 3c
