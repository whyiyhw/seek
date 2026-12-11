package opencodeauth

import (
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/modelcap"
)

// LaneHasCredential reports whether a curated lane has anything to
// authenticate with: a static key for any lane, or — for opencode — a
// stored browser login. Same presence gate as cmd/seek's buildProvider,
// so a lane never appears in a dropdown (ACP session/new, web settings
// panel) and then fails on the first prompt.
//
// It lives here, not in internal/modelcap where the menus are, because
// reading the stored login means importing this package — a credential
// store with its own OAuth client — and modelcap is kernel
// (scripts/kernel-packages.txt). The dependency points periphery ->
// kernel instead (v8 §9.9).
func LaneHasCredential(cfg config.Config, lane string) bool {
	if config.KeyFor(cfg, lane) != "" {
		return true
	}
	if lane == modelcap.LaneOpenCode {
		if cred, ok := Load(); ok && cred.Valid() {
			return true
		}
	}
	return false
}
