### 焦点环写进 :has() 会压掉拖放虚线——:has 的参数计入特异性

- **Saw**: c_jkyu7a 焦点环 `form:has(#input:focus-visible)` 让输入框聚焦时拖放的 `body.dropping form` 2px dashed 落点提示被实环顶掉；go test 全绿。
- **Why**: `:has()` 参数计入特异性：(1,1,1) > `body.dropping form` 的 (0,1,1)。#input 带 autofocus，聚焦是常态。
- **Fix**: 环规则加 `body:not(.dropping)` 前缀；`TestWeb_A11yBaselineDetects` 钉住。
- **Lesson**: 新样式与既有状态样式落同一属性时先数特异性；无头镜头带两态叠加（聚焦 × 拖放）。
- **Refs**: `webfrontend.html` 该规则注释、卡 c_jkyu7a。
