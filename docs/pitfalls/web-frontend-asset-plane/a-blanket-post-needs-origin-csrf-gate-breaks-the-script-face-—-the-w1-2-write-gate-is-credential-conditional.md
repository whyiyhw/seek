### A blanket "POST needs Origin" CSRF gate breaks the script face — the W1.2 write gate is credential-conditional
- **Saw**: §5.2 read literally would 403 every curl POST `/msg?token=` — no Origin outside browsers.
- **Why**: CSRF is cookie-born; a query/Bearer token already proves possession.
- **Fix**: `authKind` reports WHICH credential passed; `writeGate` runs only on the `credCookie` path (`c_w5lidm`).
- **Lesson**: CSRF gates key off the credential form, not the HTTP method.
- **Refs**: `internal/controlplane/webfrontend_auth.go` `writeGate`; `docs/prd/feature-web-frontend.md` §5.2.
