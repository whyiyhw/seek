### 无头探针量焦点环的两个假阴性——页面不持系统焦点、注入 style 被 CSP 拦

- **Saw**: c_jkyu7a 探针首轮：输入的 `outline` 全读成 `none`；A/B 样式对照两版读数一样。
- **Why**: ① 无头页可能不持系统焦点（`about:blank` 起步再 `Page.navigate` 时 `document.hasFocus()` 为 false），`:focus-visible` 不匹配；② 页面 CSP 的 `style-src` 只认哈希钉住的块，脚本注入的 `<style>` 被丢。
- **Fix**: ① CDP 先调 `Emulation.setFocusEmulationEnabled`；② 对照样式走 CSSOM（逐元素 `el.style`）。
- **Lesson**: 量状态相关样式前先验证状态到位（`matches(':focus-visible')`）；对照组与实验组读数完全一致，先怀疑注入没生效。
- **Refs**: 卡 c_jkyu7a（探针在 out/，不入库）。
