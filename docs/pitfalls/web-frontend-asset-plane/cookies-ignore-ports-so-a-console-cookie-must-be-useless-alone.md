### Cookies ignore ports, so a console cookie must be useless alone
- **Saw**: the cookie held the token, and Chrome sent it to every server on 127.0.0.1, whatever the port.
- **Why**: cookies scope by host. HttpOnly, SameSite and an Origin gate don't help: a server replays headers at will.
- **Fix**: cookie and `localStorage` key, both derived from the token, both required.
- **Lesson**: only origin storage is per port; anything a cookie opens, a neighbouring port opens too.
- **Refs**: `internal/controlplane/webfrontend_auth.go` `webKeyParam`; `TestWeb_CookieReplayedFromAnotherPort`.
