### toLocaleString 是环境态——中文界面里渲染出「11/20/2026, 7:00:00 PM」，且测试断言随运行机器的语言漂移
- **Saw**: zh 侧栏会话行显示 `11/20/2026, 7:00:00 PM · 3 turns · deepseek-chat`（英文长日期、带秒、混语）；换机器或无头 `--lang` 又变形。
- **Why**: `Date#toLocaleString()` 的 locale 与默认选项取自浏览器/系统，en-* 默认带秒与 AM/PM——时间格式外包给了运行环境。
- **Fix**: 手拼 `fmtWhen`（MM-DD HH:mm，跨年补 YYYY-）/ `fmtDay`（MM-DD）；`fmtTurns` 把 `"N turns"` 归一成 `「N 轮」`；替换全部 `toLocaleString` 调用点（侧栏/会话元信息/`@` 候选/子代理/记忆/统计下拉/趋势 tooltip 与 x 轴），c_jf3grt。
- **Lesson**: 跨环境确定的文案别骑 locale API；`Number#toLocaleString`（千分位）不受此限。
- **Refs**: `internal/controlplane/webfrontend.html`、`scripts/web-sessions-headless.mjs`
