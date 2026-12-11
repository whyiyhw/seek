package opencodeauth

import (
	"testing"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/modelcap"
)

// TestLaneHasCredential pins the presence gate both surfaces share: a config
// key counts for any lane; only opencode also accepts a stored browser
// login.
func TestLaneHasCredential(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	for _, env := range []string{
		"DEEPSEEK_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY",
		"GEMINI_API_KEY", "GLM_API_KEY", "OPENCODE_API_KEY", "OPENDESIGN_API_KEY",
	} {
		t.Setenv(env, "")
	}
	if LaneHasCredential(config.Config{}, "deepseek") {
		t.Error("no key must mean no credential")
	}
	var cfg config.Config
	config.SetKey(&cfg, "glm", "k")
	if !LaneHasCredential(cfg, "glm") {
		t.Error("a config key must satisfy the gate")
	}
	if LaneHasCredential(cfg, "deepseek") {
		t.Error("another lane's key must not leak")
	}
	t.Setenv("OPENDESIGN_API_KEY", "sk-amr-k")
	if !LaneHasCredential(config.Config{}, modelcap.LaneOpenDesign) {
		t.Error("an env key must satisfy the gate")
	}
}
