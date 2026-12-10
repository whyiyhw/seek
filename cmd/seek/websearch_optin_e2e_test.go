package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWebSearch_OptInViaConfig pins the 2026-12 decision that web_search
// is default-off: on the deepseek lane (the only lane that can mount it)
// the registry lacks it without config, gains it with `"web_search": true`,
// and SEEK_NO_WEBSEARCH still wins over the config. The registry is read
// off -tools' unknown-name error, which lists every mounted tool and exits
// before any network call.
func TestWebSearch_OptInViaConfig(t *testing.T) {
	bin := buildSeekBin(t)
	cases := []struct {
		name     string
		config   string
		killEnv  bool
		wantTool bool
	}{
		{"absent key → off", `{}`, false, false},
		{"explicit false → off", `{"web_search": false}`, false, false},
		{"true → on", `{"web_search": true}`, false, true},
		{"true + SEEK_NO_WEBSEARCH → off", `{"web_search": true}`, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "-p", "hi", "--provider", "deepseek", "--no-cron-tick", "-tools", "zz_not_a_tool")
			cmd.Dir = dir
			env := append(os.Environ(),
				"SEEK_HOME="+dir,
				"HOME="+dir,
				"DEEPSEEK_API_KEY=e2e-key",
				"SEEK_AUTO_DISTILL=0",
				"SEEK_AUTO_DREAM=0",
				"SEEK_NO_WEBSEARCH=",
			)
			if tc.killEnv {
				env = append(env, "SEEK_NO_WEBSEARCH=1")
			}
			cmd.Env = env
			var errBuf bytes.Buffer
			cmd.Stderr = &errBuf
			_ = cmd.Run() // exit 2 by design (unknown tool name)
			var avail string
			for _, line := range strings.Split(errBuf.String(), "\n") {
				if strings.HasPrefix(line, "available tools:") {
					avail = line
				}
			}
			if avail == "" {
				t.Fatalf("no 'available tools:' line in stderr:\n%s", errBuf.String())
			}
			has := strings.Contains(avail+",", " web_search,")
			if has != tc.wantTool {
				t.Errorf("web_search mounted=%v, want %v\n%s", has, tc.wantTool, avail)
			}
		})
	}
}
