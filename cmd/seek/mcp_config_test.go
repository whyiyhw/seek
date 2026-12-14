package main

import (
	"testing"

	"github.com/whyiyhw/seek/internal/mcpconfig"
	"github.com/whyiyhw/seek/internal/permission"
)

func TestMCPServerConfigs_ProjectsTransports(t *testing.T) {
	no := false
	pol, err := permission.New(t.TempDir(), permission.PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	got := mcpServerConfigs(mcpconfig.Config{MCPServers: map[string]mcpconfig.ServerEntry{
		"web":   {Type: "http", URL: "https://h/mcp", Headers: map[string]string{"Authorization": "Bearer t"}, Prefix: &no, Guard: true},
		"local": {Command: "npx", Args: []string{"-y"}, Env: map[string]string{"K": "v"}},
		"old":   {Type: "sse", URL: "https://h/sse"},
	}}, pol)
	if _, ok := got["old"]; ok || len(got) != 2 {
		t.Fatalf("unsupported transport must be skipped: %+v", got)
	}
	web := got["web"]
	if web.URL != "https://h/mcp" || web.Command != "" || !web.NoPrefix ||
		len(web.Headers) != 1 || web.Headers[0].Name != "Authorization" || web.Headers[0].Value != "Bearer t" {
		t.Fatalf("web = %+v", web)
	}
	if !web.Guard || web.Policy != pol {
		t.Fatalf("web guard/policy not projected: %+v", web)
	}
	local := got["local"]
	if local.URL != "" || local.Command != "npx" || len(local.Env) != 1 || local.Env[0] != "K=v" || local.NoPrefix {
		t.Fatalf("local = %+v", local)
	}
	if local.Guard || local.Policy != pol {
		t.Fatalf("local guard must default off while policy still rides: %+v", local)
	}
}
