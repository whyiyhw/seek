### 焦点圈养用裸 `[href]` 选择器把 SVG `<use>` 图标也算进来——列表末尾判定永远撞不上，正向 Tab 不绕回，而 Shift+Tab 假绿
- **Saw**: 设置面板改成可编辑（表单控件进圈养名单）后，无头景 3c「Tab 在框内末尾绕回第一个可聚焦元素」红（`focus=` 空），而同一景的 Shift+Tab 一条仍绿（2026-12-01，c_o4v4h7 返工第 1 轮）。
- **Why**: 名单写的是 `button:not(:disabled), input…, select…, textarea…, [href]`。裸 `[href]` 命中 SVG sprite 里的 `<use href="#i-x">` 一类元素（全页 25 处），它们不可聚焦却排在 `#set-body` 之后、列表最末——末尾元素永远不可能是 `document.activeElement`，正向「撞到末位就绕回」永不触发。反过来 Shift+Tab 判的是首位（`set-close` 真在第一位），所以照样绿：一侧失败、一侧假绿，最容易误判成「圈养没坏」。
- **Fix**: 选择器收窄成 `a[href]`（真可聚焦的链接），并在注释里写明为什么不许裸 `[href]`；无头景 3c 两条断言此时一起过（`webfrontend.html` `modalKeys`）。
- **Lesson**: 「可聚焦元素」选择器要按**真正可聚焦**来写——`[href]`、`[tabindex]` 这类属性选择器会被 SVG/Sprite/装饰元素蹭上。首尾两侧的圈养断言必须成对看：单侧绿不代表名单对，只代表那一侧的边界恰好没被污染。
- **Refs**: `internal/controlplane/webfrontend.html`（`modalKeys`），`scripts/web-theme-headless.mjs` 景 3c
