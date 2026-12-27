// `seek acp` stops flag.Parse at the "acp" positional, so no flag is ever
// consumed on this lane; its settings arrive as env vars.
package acp

import (
	"strings"
)

// YoloEnvVar elevates the headless ACP lane from PrefAsk (an unanswered
// request denies) to PrefYolo. Trusted local headless only: it permits bash
// and every other gated action, and child processes inherit it.
const YoloEnvVar = "SEEK_ACP_YOLO"

// YoloFromEnv reports whether YoloEnvVar asks the ACP lane to run with
// PrefYolo. getenv is injected (os.Getenv in cmd/seek, a stub in tests)
// so the parsing is deterministic under test.
func YoloFromEnv(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(getenv(YoloEnvVar)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Startup provider/model pins for the ACP lane only (flags cannot reach it);
// whitespace-only counts as unset.
const (
	ProviderEnvVar = "SEEK_ACP_PROVIDER"
	ModelEnvVar    = "SEEK_ACP_MODEL"
)

// ProviderModelFromEnv resolves the startup provider/model pins; empty strings
// mean not pinned.
func ProviderModelFromEnv(getenv func(string) string) (provider, model string) {
	if getenv == nil {
		return "", ""
	}
	provider = strings.TrimSpace(getenv(ProviderEnvVar))
	model = strings.TrimSpace(getenv(ModelEnvVar))
	return provider, model
}
