### Zhipu bills by URL, not by key: a Coding Plan key on /api/paas/v4 charges the recharge balance (or errors 1113)
- **Saw**: `--provider=glm` + Coding Plan key 扣了充值余额（空 → `1113`「余额不足或无可用资源包」）；默认钉死 `/api/paas/v4`，config 无 `base_url`，只有 TUI 看不见的 `--base-url`。
- **Why**: `open.bigmodel.cn/api/paas/v4/chat/completions` = 按量付费；`…/api/coding/paas/v4/chat/completions` = Coding Plan 额度；第三套 `/api/anthropic`。Key 长得一样。
- **Fix**: `config.ProviderConfig.BaseURL` + `config.BaseURLFor`（`GLM_BASE_URL` > config），由 `glmEndpoint(cfg, flag)` 解析：override > `--base-url` > `glmBaseURL`，默认不变。实测：`/api/monitor/usage/quota/limit`（裸 key，无 `Bearer`）报 5h + 周窗口；`base_url` 原样 POST，`…/api/coding/paas/v4` 404（`path:"/v4"`），401 = key 失效。
- **Lesson**: 账单按 URL 拆，端点就是契约——钉死默认会静默记到另一边，override 要和默认一起发；「两条路径共用限额」这种话，只有用真 key 各打一次才敢说。
- **Refs**: `cmd/seek/main.go:glmEndpoint` / `glmBaseURL` / `glmCodingPlanBaseURL`, `internal/config/config.go:ProviderConfig` / `BaseURLFor`, `cmd/seek/setup.go`, `docs/guide-config.md` §3
