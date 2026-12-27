package main

// Background memory lane: write-side memory work (dream, distill, observe)
// bills the OpenDesign subscription by default, not the DeepSeek per-token
// key. ACP sessions are excluded so bot sessions never write the user's
// soul.md.

import (
	"os"
	"strings"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

const (
	// memoryLaneDefaultModel is the gateway-served id the pipeline
	// addresses by default. Cheap tier on purpose: dream/distill are
	// background consolidation, not interactive quality surface.
	memoryLaneDefaultModel = "deepseek-v4.1-flash-eco"

	memoryLaneBaseURLEnv = "SEEK_MEMORY_BASE_URL"
	memoryLaneModelEnv   = "SEEK_MEMORY_MODEL"
)

// nil means "no write-side memory pipeline".
func memoryLaneClient(cfg config.Config, acpLane bool) *deepseek.Client {
	if acpLane {
		return nil
	}
	key := config.KeyFor(cfg, "memory")
	if key == "" {
		key = config.KeyFor(cfg, "opendesign")
	}
	if key == "" {
		return nil
	}
	return deepseek.New(
		deepseek.WithAPIKey(key),
		deepseek.WithBaseURL(memoryLaneBaseURL(cfg)),
	)
}

// memoryLaneModel resolves the model id the pipeline addresses.
func memoryLaneModel() string {
	if v := strings.TrimSpace(os.Getenv(memoryLaneModelEnv)); v != "" {
		return v
	}
	return memoryLaneDefaultModel
}

// pkg/deepseek appends "/chat/completions" itself, but the opendesign resolver
// returns the full POST URL, so the suffix is trimmed when inheriting.
func memoryLaneBaseURL(cfg config.Config) string {
	if v := strings.TrimSpace(os.Getenv(memoryLaneBaseURLEnv)); v != "" {
		return v
	}
	if v := config.BaseURLFor(cfg, "memory"); v != "" {
		return v
	}
	return strings.TrimSuffix(opendesignEndpoint(cfg, ""), "/chat/completions")
}
