// Context-window reporting through ACP's `usage_update` (used, size, cost);
// extras go under `_meta`, since an unknown variant makes strict clients drop
// the notification. Thresholds come from internal/budget.
package acp

import (
	"fmt"
	"strings"
)

// CtxAlertEnvVar turns the threshold-crossing usage frame off when set to
// 0/false/no/off; default on.
const CtxAlertEnvVar = "SEEK_ACP_CTX_ALERT"

// CtxAlertFromEnv resolves CtxAlertEnvVar; only an explicit falsy value
// disables.
func CtxAlertFromEnv(getenv func(string) string) bool {
	if getenv == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CtxAlertEnvVar))) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

// Severity labels for `_meta.seek.ctx.severity`, mirroring budget.Severity.
const (
	CtxSeverityOK       = "ok"
	CtxSeverityWarn     = "warn"
	CtxSeverityCritical = "critical"
)

// UsageUpdate builds a `usage_update`: used is the last turn's
// prompt+completion tokens (not a cumulative sum), alert adds `alert` and
// `notice`. The caller never sends size <= 0.
func UsageUpdate(sessionID string, used, size, percent int, sev string, alert bool) SessionUpdate {
	ctx := map[string]any{
		"percent":  percent,
		"severity": sev,
	}
	if alert {
		ctx["alert"] = sev
		if sev == CtxSeverityCritical {
			ctx["notice"] = fmt.Sprintf("ctx %d%% — /compact soon", percent)
		} else {
			ctx["notice"] = fmt.Sprintf("ctx %d%%", percent)
		}
	}
	return SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "usage_update",
		"used":          used,
		"size":          size,
		"_meta":         map[string]any{"seek": map[string]any{"ctx": ctx}},
	}}
}
