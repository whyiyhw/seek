package main

import (
	"fmt"
	"os"

	"github.com/whyiyhw/seek/internal/mcpconfig"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/tools/mcptool"
	"github.com/whyiyhw/seek/pkg/mcp"
)

// mcpServerConfigs projects mcp.json onto LoadServers' input: stdio
// entries spawn Command, http entries (Claude Code's `"type": "http"`
// shape, or a url-only Cursor entry) dial URL with Headers. An entry
// naming an unsupported transport is reported on stderr and skipped —
// the same non-fatal posture as a server that will not start.
// policy rides every entry so a "guard": true server gets the session
// policy; unguarded entries ignore it.
func mcpServerConfigs(cfg mcpconfig.Config, policy *permission.Policy) map[string]mcptool.ServerConfig {
	servers := make(map[string]mcptool.ServerConfig, len(cfg.MCPServers))
	for name, e := range cfg.MCPServers {
		transport, err := e.Transport()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mcp: mcp server %q: %v\n", name, err)
			continue
		}
		if transport == "http" {
			sc := mcptool.ServerConfig{URL: e.URL, NoPrefix: !e.UsePrefix(), Guard: e.Guard, Policy: policy}
			for _, h := range e.HeaderList() {
				sc.Headers = append(sc.Headers, mcp.Header{Name: h[0], Value: h[1]})
			}
			servers[name] = sc
			continue
		}
		servers[name] = mcptool.ServerConfig{
			Command:  e.Command,
			Args:     e.Args,
			Env:      mcptool.EnvMapToSlice(e.Env),
			NoPrefix: !e.UsePrefix(),
			Guard:    e.Guard,
			Policy:   policy,
		}
	}
	return servers
}
