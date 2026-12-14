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
	// Prefix opts out of the default "<server>__<tool>" registration:
	// an explicit false restores the server's bare tool names. Absent
	// or true keeps the prefixed form (the default). Pointer so the
	// absent case is distinguishable from an explicit false. Escape
	// hatch only — not advertised.
	Prefix *bool `json:"prefix,omitempty"`
	// Hint is optional free-form guidance (最高优先) describing what
	// this server is for and when to reach for its tools. When set, it
	// replaces seek's own per-server copy in the system-prompt MCP
	// section verbatim — the user knows their server better than seek
	// does (docs/prd/archive/feature-mcp-client.md §3.2, tier 1 of 3).
	Hint string `json:"hint,omitempty"`
	// Guard opts this server's tools into seek's permission gate
	// (permission.KindMCP): readOnlyHint tools pass, everything else
	// asks under PrefAsk and is denied under PrefDeny / plan-analyze.
	// Absent/false keeps the historical ungated behaviour, so existing
	// rosters (butler, semble, …) are unchanged.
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

// Config is the top-level structure of mcp.json.
type Config struct {
	MCPServers map[string]ServerEntry `json:"mcpServers"`
	// MCPPrompt disables the system-prompt MCP section when explicitly
	// set to false. Tools stay registered — only the prompt guidance is
	// suppressed (the A2 "tool exists, no guidance" eval arm, §5.1).
	// nil (absent) means enabled; a pointer distinguishes the two.
	MCPPrompt *bool `json:"mcp_prompt,omitempty"`
}

// PromptEnabled reports whether the system-prompt MCP section should be
// assembled. Default true; only an explicit "mcp_prompt": false in
// mcp.json turns it off.
func (c Config) PromptEnabled() bool {
	return c.MCPPrompt == nil || *c.MCPPrompt
}

// Load reads the config from the default path (~/.seek/mcp.json, or
// $SEEK_HOME/mcp.json if SEEK_HOME is set).
// Returns an empty Config (not an error) when the file does not exist —
// having no MCP servers configured is a normal, valid state.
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
