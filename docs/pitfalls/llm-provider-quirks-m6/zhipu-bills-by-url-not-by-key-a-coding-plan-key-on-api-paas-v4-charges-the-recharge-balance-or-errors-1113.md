### Zhipu bills by URL, not by key: a Coding Plan key on /api/paas/v4 charges the recharge balance (or errors 1113)
- **Saw**: `--provider=glm` + Coding Plan key billed the recharge balance (empty → `1113`「余额不足或无可用资源包」); the pinned default was `/api/paas/v4` with no config override.
- **Why**: `open.bigmodel.cn/api/paas/v4/…` = pay-as-you-go; `…/api/coding/paas/v4/…` = Coding Plan quota; `/api/anthropic` for the Anthropic protocol. Keys look identical.
- **Fix**: `config.BaseURLFor` (`GLM_BASE_URL` > config) resolved by `glmEndpoint(cfg, flag)`: override > `--base-url` > `glmBaseURL` (default unchanged). Live check 2026-11-18: `/api/monitor/usage/quota/limit` (raw key, no `Bearer`) reports 5h + weekly windows; `base_url` POSTs verbatim, so a wrong suffix 404s (`path:"/v4"`); 401 = stale key.
- **Lesson**: billing split by URL makes the endpoint part of the contract — ship the override with the pinned default, and test both real-key paths.
- **Refs**: `cmd/seek/main.go:glmEndpoint`, `internal/config/config.go:BaseURLFor`, `docs/guide-config.md` §3
