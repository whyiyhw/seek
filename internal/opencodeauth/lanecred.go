package opencodeauth

import (
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/modelcap"
)

// Same presence gate as cmd/seek's buildProvider, so no lane is offered that
// fails on first prompt. Lives here because modelcap is kernel and must not
// import a credential store.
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
