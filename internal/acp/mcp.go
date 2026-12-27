// MCP passthrough: wire shape of session/new's `mcpServers` and its projection
// onto launch parameters. stdio and http are connectable; sse and acp entries
// are skipped with a stderr note.
package acp

import (
	"fmt"
	"net/url"
	"strings"
)

// MCPServer is one entry of session/new's mcpServers array. Variants are
// flattened because some clients omit the `type` discriminant.
type MCPServer struct {
	// Type is "stdio" (or "" — the stdio variant historically carried no
	// discriminant on the wire), "http", "sse", or "acp".
	Type string `json:"type,omitempty"`
	// Name is the human-readable server name; it becomes the middle
	// segment of every tool name (see MCPTarget.ToolPrefix).
	Name string `json:"name"`
	// URL is the http variant's endpoint (used verbatim, query included).
	URL string `json:"url,omitempty"`
	// Headers ride every request to an http server — Paseo puts its
	// bearer token here, so values are never logged.
	Headers []MCPHeader `json:"headers,omitempty"`
	// Command is the server executable's absolute path (ACP requires
	// absolute; seek passes it to exec verbatim and lets a missing
	// binary fail loudly at spawn).
	Command string `json:"command,omitempty"`
	// Args are the server's command-line arguments.
	Args []string `json:"args,omitempty"`
	// Env are extra variables for the child's environment. seek scrubs
	// the parent environment first (internal/childenv), so this is the
	// ONLY way an injected server sees a credential.
	Env []MCPEnvVar `json:"env,omitempty"`
}

// MCPEnvVar is one {name,value} pair of an McpServer's env array.
type MCPEnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPHeader is one {name,value} pair of an http McpServer's headers.
type MCPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPTarget is one connectable server: the declaration projected onto a
// transport pkg/mcp speaks. URL != "" selects Streamable HTTP (Headers
// apply); otherwise Command/Args/Env launch a stdio child.
type MCPTarget struct {
	Name    string
	Command string
	Args    []string
	// Env is already in "KEY=VALUE" form — the shape pkg/mcp's
	// ServerConfig takes, so cmd/seek stays a pass-through.
	Env []string

	URL     string
	Headers []MCPHeader
}

// IsHTTP reports whether this target uses the Streamable HTTP transport.
func (s MCPTarget) IsHTTP() bool { return s.URL != "" }

// ToolPrefix is the registration prefix "mcp__<server>__". Dots are unusable:
// providers restrict function names to ^[a-zA-Z0-9_-]{1,64}$. See
// docs/pitfalls/mcp-bridge-tool-naming/.
func (s MCPTarget) ToolPrefix() string { return "mcp__" + sanitizeSegment(s.Name) + "__" }

// maxNameSegment bounds the server segment so tool names still fit under the
// provider's 64-character function-name limit.
const maxNameSegment = 32

// sanitizeSegment folds a server name into [A-Za-z0-9_-]; a dot would 400 the
// first request.
func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if len(out) > maxNameSegment {
		out = out[:maxNameSegment]
	}
	if out == "" {
		out = "server"
	}
	return out
}

// MCPTargets returns the connectable subset in declaration order; others go to
// skipped so session/new still succeeds. A reason never contains a header
// value or URL query, which may carry credentials.
func MCPTargets(roster []MCPServer) (out []MCPTarget, skipped []string) {
	for i, s := range roster {
		switch s.Type {
		case "", "stdio", "http":
		default:
			skipped = append(skipped, fmt.Sprintf("%s: type %q is not supported (stdio and http only)", entryName(s, i), s.Type))
			continue
		}
		if strings.TrimSpace(s.Name) == "" {
			skipped = append(skipped, fmt.Sprintf("#%d: missing name", i))
			continue
		}
		if s.Type == "http" {
			if reason := badHTTPURL(s.URL); reason != "" {
				skipped = append(skipped, fmt.Sprintf("%s: %s", s.Name, reason))
				continue
			}
			srv := MCPTarget{Name: s.Name, URL: s.URL}
			for _, h := range s.Headers {
				if h.Name == "" {
					continue // unusable header; same rule as an unnamed env entry
				}
				srv.Headers = append(srv.Headers, h)
			}
			out = append(out, srv)
			continue
		}
		if strings.TrimSpace(s.Command) == "" {
			skipped = append(skipped, fmt.Sprintf("%s: missing command", s.Name))
			continue
		}
		srv := MCPTarget{Name: s.Name, Command: s.Command, Args: s.Args}
		for _, e := range s.Env {
			if e.Name == "" {
				continue // unusable child-env entry; same rule as childenv.Scrub
			}
			srv.Env = append(srv.Env, e.Name+"="+e.Value)
		}
		out = append(out, srv)
	}
	return out, skipped
}

// badHTTPURL returns why u cannot be an http MCP endpoint, or "".
func badHTTPURL(u string) string {
	if strings.TrimSpace(u) == "" {
		return "missing url"
	}
	p, err := url.Parse(u)
	if err != nil {
		return "invalid url"
	}
	if p.Scheme != "http" && p.Scheme != "https" {
		return fmt.Sprintf("url scheme %q is not http/https", p.Scheme)
	}
	if p.Host == "" {
		return "url has no host"
	}
	return ""
}

func entryName(s MCPServer, i int) string {
	if s.Name != "" {
		return s.Name
	}
	return fmt.Sprintf("#%d", i)
}
