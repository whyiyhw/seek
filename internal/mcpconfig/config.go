// Package mcpconfig parses ~/.seek/mcp.json — the MCP server
// configuration file. The format is compatible with Claude Code and
// Cursor so users can copy their server lists across tools without
// rewriting them; only the file location is seek-specific now.
package mcpconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/whyiyhw/seek/internal/paths"
)

// ServerEntry is one entry in the mcpServers map. Either a stdio server
// (Command/Args/Env) or — Claude Code's shape — a Streamable HTTP one
// (`"type": "http"`, URL, Headers).
type ServerEntry struct {
	// Type is "stdio" / "" (spawn Command) or "http" (Streamable HTTP to
	// URL). "sse" — the deprecated HTTP+SSE transport — is not spoken.
	Type string `json:"type,omitempty"`
	// URL is the http server's endpoint. A URL without a type means http
	// (Cursor writes url-only entries).
	URL string `json:"url,omitempty"`
	// Headers ride every request to an http server (auth). Literal
	// values: no ${VAR} expansion.
	Headers map[string]string `json:"headers,omitempty"`

	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	// Pointer so absent (prefixed "<server>__<tool>", the default) differs
	// from an explicit false (bare tool names).
	Prefix *bool `json:"prefix,omitempty"`
	// Hint, when set, replaces seek's per-server copy in the system-prompt MCP
	// section verbatim.
	Hint string `json:"hint,omitempty"`
	// Guard puts this server's tools behind the permission gate
	// (permission.KindMCP); off by default.
	Guard bool `json:"guard,omitempty"`
}

// UsePrefix reports whether this server's tools should register under
// the "<server>__<tool>" form (the default). False only when the
// config says "prefix": false explicitly.
func (e ServerEntry) UsePrefix() bool {
	return e.Prefix == nil || *e.Prefix
}

// Transport resolves the entry's transport: "stdio", "http", or an error
// naming what is unsupported.
func (e ServerEntry) Transport() (string, error) {
	switch e.Type {
	case "", "stdio":
		if e.Type == "" && e.URL != "" {
			return "http", nil
		}
		return "stdio", nil
	case "http":
		if e.URL == "" {
			return "", fmt.Errorf("type %q needs a url", e.Type)
		}
		return "http", nil
	default:
		return "", fmt.Errorf("type %q is not supported (stdio and http only)", e.Type)
	}
}

// HeaderList returns Headers as name-sorted pairs: a map has no order,
// and a stable request shape keeps behaviour reproducible.
func (e ServerEntry) HeaderList() [][2]string {
	if len(e.Headers) == 0 {
		return nil
	}
	names := make([]string, 0, len(e.Headers))
	for k := range e.Headers {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([][2]string, 0, len(names))
	for _, k := range names {
		out = append(out, [2]string{k, e.Headers[k]})
	}
	return out
}

type Config struct {
	MCPServers map[string]ServerEntry `json:"mcpServers"`
	// false suppresses only the system-prompt MCP section; tools stay
	// registered. nil means enabled.
	MCPPrompt *bool `json:"mcp_prompt,omitempty"`
}

// PromptEnabled reports whether the system-prompt MCP section should be
// assembled. Default true; only an explicit "mcp_prompt": false in
// mcp.json turns it off.
func (c Config) PromptEnabled() bool {
	return c.MCPPrompt == nil || *c.MCPPrompt
}

// A missing file returns an empty Config, not an error.
func Load() (Config, error) {
	path, err := paths.MCPConfig()
	if err != nil {
		return Config{}, err
	}
	return LoadFrom(path)
}

// LoadFrom reads config from a specific file path. Returns an empty
// Config if the file does not exist.
func LoadFrom(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("mcpconfig: read %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("mcpconfig: parse %s: %w", path, err)
	}
	return cfg, nil
}
