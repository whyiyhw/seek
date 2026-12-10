### TLS handshake timeout is a 10s stdlib default, not "endpoint down" — and a 500ms retry walks back into the same stall
- **Saw**: an OpenDesign round died: `net/http: TLS handshake timeout (after 2 attempts)`.
- **Why**: neither client passed a `Transport`, so both inherited `http.DefaultTransport`'s 10s `TLSHandshakeTimeout` — wrong for a proxied streaming POST (`HTTPS_PROXY`→mihomo); the fixed 500ms retry ignored failure class, so a timeout re-entered the stall.
- **Fix**: `pkg/llm/httpclient.go`: one shared client for all 3 adapters (handshake 20s, `NewHTTPClient()` = `sync.OnceValue` clone of `DefaultTransport`); `pkg/deepseek/client.go` mirrors it + `WithHTTPClient`; a timeout earns a long wait (`retry.TimeoutWait`).
- **Lesson**: ask whose deadline fired before blaming the endpoint — stdlib defaults fit web pages, not proxied streams; test that the deadline actually fires.
- **Refs**: `pkg/retry/retry.go`, `pkg/llm/httpclient_test.go`, `pkg/llm/provider/openai/transport_test.go`, `pkg/deepseek/retry_timeout_test.go`, cards c_3j2ovf / c_koutux / c_46gjsq
