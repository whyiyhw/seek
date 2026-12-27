package llm

import (
	"net/http"
	"sync"
	"time"
)

// HandshakeTimeout is the second-tier TLS-handshake budget (stdlib's 10s is
// too short through a proxy). pkg/deepseek keeps its own copy; keep the values
// equal.
const HandshakeTimeout = 20 * time.Second

// httpClientTimeout is the whole-request cap. It has to clear a long
// streamed answer, so it is deliberately generous; the handshake budget
// above is the part that must be tighter than the stdlib.
const httpClientTimeout = 5 * time.Minute

// One transport, so all second-tier adapters share a connection pool; cloned
// from DefaultTransport, only the handshake budget differs.
var transport = sync.OnceValue(func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSHandshakeTimeout = HandshakeTimeout
	return t
})

// NewHTTPClient returns the *http.Client every second-tier provider adapter
// should use: a 5-minute request cap over the shared transport (see transport)
// with the raised handshake budget.
func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: httpClientTimeout, Transport: transport()}
}
