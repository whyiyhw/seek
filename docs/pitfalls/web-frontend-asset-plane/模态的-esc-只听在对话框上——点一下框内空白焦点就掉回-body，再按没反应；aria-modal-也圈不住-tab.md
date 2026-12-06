### 模态的 Esc 只听在对话框上——点一下框内空白焦点就掉回 body，再按没反应；aria-modal 也圈不住 Tab
- **Saw**: W6-6 无头验收全绿，但 CDP 真实键鼠复测：点 tab 栏下方空白按 Esc 模态不动；从最后一个 tab 按 Tab 焦点落到背景侧栏按钮，连按 12 次到工作区表头（c_ekuuof）。
- **Why**: 监听挂在 `#settings` 上，只收框内冒泡的 keydown；点空白后焦点回 `<body>`，按键不经过对话框；`aria-modal="true"` 只是给读屏的声明；`dispatchEvent` 不移动焦点，无头脚本测不出。
- **Fix**: 键盘监听改挂 `document`——`openSettings` 挂、`closeSettings` 摘；Tab 落到首尾或框外时焦点绕回；补景 3c；`assertNoResidentGlobalKeydown` 细化为「有挂必有摘」。
- **Lesson**: 模态键盘语义要用真实输入事件验（`Input.dispatchKeyEvent` / `dispatchMouseEvent`）；`aria-modal` 是承诺不是实现，承诺了就得自己圈养焦点。
- **Refs**: `internal/controlplane/webfrontend.html`（`modalKeys`）、`scripts/web-theme-headless.mjs` 景 3c、`webfrontend_test.go`、c_ekuuof
