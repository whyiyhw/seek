### SSE handler flushed headers before subscribing — a frame sent right after the 200 was dropped
- **Saw**: on ubuntu CI under -race, one `internal/controlplane` stream test failed per run, a different one each time, with `no "<x>" frame arrived within 5s`.
- **Why**: `handleEvents` flushed `retry:` (which lets the client's GET and `EventSource.onopen` return) and only then called `subscribe`. A broadcast in that window found no subscriber and was dropped. Older tests had hidden this by polling the hub.
- **Fix**: subscribe before the first flush. `TestWeb_EventsSubscribedWhenHeadersArrive` reads the hub's count inside `Flush`, so the old order fails every time instead of once per race.
- **Lesson**: a client seeing "connected" must imply the server is subscribed. Test that contract at the flush, not with a poll.
- **Refs**: `internal/controlplane/webfrontend.go:handleEvents`
