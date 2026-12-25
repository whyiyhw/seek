package skillcli

// query_dangling_test.go — load warnings reach the human on `seek skill list`
// (card c_conoes). The loader used to report a dangling symlink only during
// process startup, and ACP clients (Paseo) never see that banner at all, so
// "my skill isn't there" had no diagnosable surface. `list` now echoes
// LoadStats.Errors on stderr, in the table AND --json modes, keeping stdout
// machine-parseable.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSkillCmd_List_ReportsLoadWarnings: a broken skill slot must say so on
// stderr while stdout stays clean (and stays valid JSON under --json).
func TestSkillCmd_List_ReportsLoadWarnings(t *testing.T) {
	skillsDir := withSeekHome(t)
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(skillsDir, "broken-slot")
	if err := os.Symlink(filepath.Join(t.TempDir(), "nope"), dangling); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}

	prev, _ := os.Getwd()
	defer os.Chdir(prev)
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"list"}, {"list", "--json"}} {
		stdout, stderr, err := runSkill(args...)
		if err != nil {
			t.Fatalf("`seek skill %v` returned %v", args, err)
		}
		if !strings.Contains(stderr, "dangling symlink") || !strings.Contains(stderr, "broken-slot") {
			t.Errorf("`seek skill %v` did not report the broken slot; stderr:\n%s", args, stderr)
		}
		if strings.Contains(stdout, "dangling symlink") {
			t.Errorf("`seek skill %v` leaked the warning onto stdout (breaks --json parsing):\n%s", args, stdout)
		}
		if len(args) == 2 {
			var rows []map[string]any
			if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
				t.Errorf("--json stdout is not valid JSON: %v\n%s", err, stdout)
			}
		}
	}
}
