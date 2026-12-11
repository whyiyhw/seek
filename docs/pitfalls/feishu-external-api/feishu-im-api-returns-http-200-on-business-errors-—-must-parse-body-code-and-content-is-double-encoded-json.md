### Feishu IM API returns HTTP 200 on business errors — must parse body `code`, and `content` is double-encoded JSON
- **Saw**: a protected bot (`feishu`/`feishu-flow` webhook) rejected a POST yet got HTTP 200 with non-zero body `code`; seek only checked `resp.StatusCode`, so the WARN never fired.
- **Why**: success is signalled in the body envelope `{code, msg, data}`, not HTTP status (only network faults give 4xx/5xx; ditto `im/v1/messages`); and `content` is a JSON *string* — `{"text":"..."}` serialized then embedded.
- **Fix**: `internal/routines` parses body `code`; `code != 0` returns an error (surfaced by `--probe`); token-invalid retries once. `content` = `json.Marshal(map[string]string{"text": s})` as a string. Old `feishu`/`feishu-flow` formats removed: `feishu` = self-built-app IM API.
- **Lesson**: read the body envelope, not HTTP status; a field typed "String" often means JSON-encoded. `tenant_access_token` lasts 7200s: cache one per `app_id`.
- **Refs**: `internal/routines/feishu_bot.go`, `internal/routines/feishu_bot_test.go` (`TestFeishuBot_BodyCodeNonZeroIsError`), `docs/guide-webhooks.md` §飞书
