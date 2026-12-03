### DeepSeek's peak/off-peak window semantics flipped on 2026-08-16 — "off-peak is the default" inverts tier logic
- **Saw**: 2026-08-13 核价：V4 自 08-16 16:00 UTC 起改峰谷计费——峰段 01:00–04:00 & 06:00–10:00 UTC（北京 09:00–12:00 / 14:00–18:00），其余谷段半价；seek 仍是促销价（$0.14/$0.28 flash）与 [00:30, 08:30) 北京窗口。改后占位测试静默失败：`noon()` 的 12:00 代表点正落在新峰→谷边界。
- **Why**: 窗口模型由「一个连续谷段、默认 standard」反转为「两个小峰段、默认谷段」；旧规则下的窗口中点因此落到新边界，答案翻转。
- **Fix**: `internal/pricing` 按 08-16 卡重挂（库存峰价 + 0.5 谷折扣）；`CurrentTier`/`NextTransition` 改 4 段 switch；代表点移到峰中 10:00，边界只留专门用例。
- **Lesson**: 价目卡要同时标「核于」与「生效于」；代表点要远离窗口边界；供应商翻转默认窗口时，重查每个 default 分支与标签，不只是常量。
- **Refs**: api-docs.deepseek.com/quick_start/pricing, `internal/pricing/pricing.go`, `internal/tui/placeholder_test.go:noon`
