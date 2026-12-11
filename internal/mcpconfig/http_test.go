package mcpconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code's http shape (and Cursor's url-only one) parse into an
// http transport; sse is refused by name.
func TestLoadFrom_HTTPEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	content := `{"mcpServers":{
		"cc":     {"type":"http","url":"https://h/mcp","headers":{"X-B":"2","Authorization":"Bearer t"}},
		"cursor": {"url":"http://127.0.0.1:1/mcp"},
		"local":  {"command":"npx"},
		"old":    {"type":"sse","url":"https://h/sse"},
		"nourl":  {"type":"http"}
	}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"cc": "http", "cursor": "http", "local": "stdio"}
	for name, tr := range want {
		got, err := cfg.MCPServers[name].Transport()
		if err != nil || got != tr {
			t.Errorf("%s: transport = %q, %v; want %q", name, got, err, tr)
		}
	}
	for _, name := range []string{"old", "nourl"} {
		if _, err := cfg.MCPServers[name].Transport(); err == nil {
			t.Errorf("%s: want a transport error", name)
		}
	}
	if _, err := cfg.MCPServers["old"].Transport(); !strings.Contains(err.Error(), `"sse"`) {
		t.Errorf("sse error should name the type: %v", err)
	}
	hs := cfg.MCPServers["cc"].HeaderList()
	if len(hs) != 2 || hs[0] != [2]string{"Authorization", "Bearer t"} || hs[1] != [2]string{"X-B", "2"} {
		t.Fatalf("headers = %v (want name-sorted)", hs)
	}
	if cfg.MCPServers["local"].HeaderList() != nil {
		t.Fatal("no headers ⇒ nil")
	}
}
