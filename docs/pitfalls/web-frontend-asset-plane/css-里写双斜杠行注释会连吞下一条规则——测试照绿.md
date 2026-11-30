### CSS 里写双斜杠行注释会连吞下一条规则——测试照绿

- **Saw**: c_jkyu7a `<style>` 里三行 `//` 说明后 `.hk-row{display:flex}` 消失，审计行塌成一串；go test、无头套件全绿。
- **Why**: `//` 不是 CSS 注释：到下一个 `{` 被当作下一条规则的选择器，非法即整条丢弃、不报错。
- **Fix**: 改 `/* */`；结构守卫加 `cssSlashCommentProblems`（含反证）。
- **Lesson**: 样式块里连注释也别写 `//`；出过图的镜头要真的看。
- **Refs**: `webfrontend_static_test.go`、卡 c_jkyu7a。
