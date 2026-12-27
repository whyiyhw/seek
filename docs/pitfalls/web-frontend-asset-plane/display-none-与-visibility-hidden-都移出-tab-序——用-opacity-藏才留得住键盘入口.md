### display:none 与 visibility:hidden 都把元素移出 Tab 序——靠 opacity 藏才留得住键盘入口
- **Saw**: 整轮「复制全文」在 `.turn-meta` 里，默认 `display: none`，靠 `.msg:hover / :focus-within` 显形。纯文本消息没有别的可聚焦后代，`:focus-within` 永远不触发，键盘走遍整页也唤不出它（2.1.1，c_tbg7zi）。
- **Why**: `display: none` 的子树不进 Tab 序；`visibility: hidden` 同样移出，拿它替换是假修。「悬停/聚焦再显示」只在行内本来就有可聚焦元素时才成立。
- **Fix**: `.turn-meta { display: flex; opacity: 0; pointer-events: none }`，显形规则只拨 `opacity` 与 `pointer-events: auto`——隐形态不吃点击是必需的，`top: -16px` 的绝对定位条会盖住上一行正文。守卫 `turnMetaHiddenProblems` 在规则体里搜两种写法即红；`web-tree-headless.mjs` 用 CDP 真 Tab（JS 合成事件不移动焦点）断言两次 Tab 落到 `.tcopy`。
- **Lesson**: 改这类样式先问「藏起来之后它还在 Tab 序里吗」，断言写成「按 N 次 Tab 落到它」，不是「类名在场」。
- **Refs**: `internal/controlplane/webfrontend.html`（`.turn-meta`）、`internal/controlplane/webfrontend_chatsem_test.go`、`scripts/web-tree-headless.mjs`（景 B2）
