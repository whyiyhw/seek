package tui

import (
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/upgrade"
)

func TestVersionCheckCmd_EnvOptOut(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	t.Setenv("SEEK_NO_UPGRADE_CHECK", "1")
	if cmd := versionCheckCmd("whyiyhw", "seek", "v0.1.0"); cmd != nil {
		t.Error("env opt-out should suppress the check")
	}
}

// TestVersionCheckCmd_DevBuild: a local build is almost always newer
// than the published release, so nudging the user to "upgrade" would
// be confusing. Skip silently for any IsDev() version.
func TestVersionCheckCmd_DevBuild(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	t.Setenv("SEEK_NO_UPGRADE_CHECK", "")
	if cmd := versionCheckCmd("whyiyhw", "seek", "dev"); cmd != nil {
		t.Error("dev build should suppress the check")
	}
	if cmd := versionCheckCmd("whyiyhw", "seek", "dev · abc1234+"); cmd != nil {
		t.Error("formatted dev banner should suppress the check")
	}
}

func TestVersionCheckCmd_FreshCacheReplay(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	t.Setenv("SEEK_NO_UPGRADE_CHECK", "")
	_ = upgrade.SaveCheckCache(upgrade.CheckCache{
		CheckedAt: time.Now(),
		LatestTag: "v0.9.0",
	})
	cmd := versionCheckCmd("whyiyhw", "seek", "v0.1.0")
	if cmd == nil {
		t.Fatal("expected a cached replay cmd")
	}
	msg := cmd()
	done, ok := msg.(versionCheckDoneMsg)
	if !ok || done.NewerTag != "v0.9.0" {
		t.Errorf("replay returned %+v, want versionCheckDoneMsg{NewerTag: v0.9.0}", msg)
	}
}

// TestVersionCheckCmd_FreshCacheNoNewer: cache says "we checked
// recently and the user was up to date" → no message. We don't keep
// polling GitHub on every launch.

func TestVersionCheckCmd_FreshCacheAlreadyUpgraded(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	t.Setenv("SEEK_NO_UPGRADE_CHECK", "")
	_ = upgrade.SaveCheckCache(upgrade.CheckCache{
		CheckedAt: time.Now(),
		LatestTag: "v0.3.1",
	})
	if cmd := versionCheckCmd("whyiyhw", "seek", "v0.3.1 · abc1234"); cmd != nil {
		t.Error("fresh cache must not replay when current already matches latest tag")
	}
}

func TestVersionCheckCmd_FreshCacheNoNewer(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	t.Setenv("SEEK_NO_UPGRADE_CHECK", "")
	_ = upgrade.SaveCheckCache(upgrade.CheckCache{
		CheckedAt: time.Now(),
		LatestTag: "", // last check found nothing newer
	})
	if cmd := versionCheckCmd("whyiyhw", "seek", "v0.1.0"); cmd != nil {
		t.Error("fresh cache with no newer version should suppress the check")
	}
}
