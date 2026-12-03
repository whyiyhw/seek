// webfrontend_settings.go

package controlplane

// Serve-side settings: the read snapshot (W5 card c_ni7mzw, feature-
// web-frontend §13.1 "设置面板") and, since c_rek5gq, the WRITE face
// (`settings/set`).
//
// READ-ONLY → WRITABLE (c_rek5gq). The panel shipped read-only because
// every knob it shows is a startup-time read of ~/.seek/config.json
// (`serve` / `default_provider` / model / `auto_compact`) that the serve
// process consumed once — an in-page write face needs a config writer,
// a restart path and a validation story, which the W5 card scoped out.
// c_rek5gq delivers the SERVER half only (the panel UI is its own card):
//
//	settings/set {<whitelist keys>} → {applied, live, restart}
//
// The whitelist lives in servecli (settingsWriteKeys — wire format:
// unknown keys are -32602 and named, never ignored) together with the
// file read-modify-write and value validation, because controlplane
// deliberately never reads or writes config.json: the snapshot is handed
// in by servecli (SetSettings) and so is the writer (SetSettingsWriter),
// the same injection shape.
//
// THE ONE INVARIANT the write path exists to keep: it must not eat
// unknown keys. Loading the file into config.Config and saving it back
// would silently drop every key this version has no struct field for —
// a user's hand-written knob, a key a future seek version wrote — so
// the writer reads the file as map[string]json.RawMessage, changes only
// the keys it was asked to change, and writes the whole map back
// (config.UpdateRaw; the atomic tmp+rename + 0600 body is shared with
// config.Save).
//
// Effect classification (what the page's hints are built on):
//
//   live    — the next message already sees it. default_provider /
//             model / temperature / auto_compact are re-read by the
//             `seek -p` CHILD the plane spawns for each message, so a
//             write lands on the next turn. This is REAL since c_rek5gq's
//             rework: the executor no longer hoists config `model` /
//             `temperature` onto the child argv, so nothing shadows the
//             child's own startup read.
//
//             Exact meaning of the `model` row: the **default for NEW
//             conversations**. A conversation being resumed keeps its
//             saved session model — cmd/seek's ladder is --model > loaded
//             session.Model > config.model > lane default, and the plane
//             passes no flag when the composer chip is unset. Switching
//             an OLD conversation's model is the chip's job (a binding-
//             level --model, c_sbiect), not this panel's.
//   restart — the RUNNING serve process read these once at startup:
//             serve.max_concurrency / serve.yolo / serve.web_addr /
//             serve.projects need `seek serve` to be restarted.
//
// The same "new conversations only" wording lives in the config key
// table (docs/guide-config.md) — the two must not drift apart.
//
// What the panel adds over reading the file is the EFFECTIVE view:
// defaults resolved (max concurrency 4, web_addr 127.0.0.1:8790), the
// build identity, and which token this page is riding.
//
// The methods hang off the frontend (not internal/rpc/methods) for the
// same reason approval/* does: the token half of the payload is
// frontend-native state, and the config halves are handed in by
// servecli at construction (controlplane never touches config.json — no
// new import edge, no second config-resolution implementation).

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/whyiyhw/seek/internal/rpc"
)

// ServeSettings is the read-only snapshot servecli hands the frontend
// at construction. Pointer-nil in WebConfig = "settings unavailable"
// (a bare frontend built by a test or an embedder), which the page
// renders as a hint rather than an error.
//
// Empty strings are meaningful: DefaultProvider empty = the child seek
// resolves the provider from the keys present (cmd/seek's auto ladder);
// Model empty = no `model` key in the config file, the subprocess uses
// its lane default (config `model` is projected since c_c2hckz). The
// page spells both out instead of inventing values.
type ServeSettings struct {
	Version         string   `json:"version"`
	DefaultProvider string   `json:"default_provider"`
	Model           string   `json:"model"`
	MaxConcurrency  int      `json:"max_concurrency"`
	Yolo            bool     `json:"yolo"`
	WebAddr         string   `json:"web_addr"`
	Projects        []string `json:"projects"`
	AutoCompact     string   `json:"auto_compact"` // human form; "" = off
}

// tokenTailLen is how much of the token the about block shows. Enough
// to tell two tokens apart at a glance, far too little to use one.
const tokenTailLen = 6

// tokenTail is the short display form of the live token ("…a1b2c3").
// It rides ensureToken, so a caller before Run (tests, a probe) gets
// the same sticky value Run would log — and never a second token.
func (f *WebFrontend) tokenTail() string {
	tok, err := f.ensureToken()
	if err != nil || tok == "" {
		return ""
	}
	if len(tok) <= tokenTailLen {
		return tok
	}
	return tok[len(tok)-tokenTailLen:]
}

// SetSettings fills the panel snapshot. servecli calls it right after
// buildFrontends, pre-Run (the §3.2 phase contract: the handler table
// is built inside Run, and no request can race a field written before
// it). Keep it a plain setter rather than a constructor argument so
// buildFrontends' signature — and every test that drives it — stays
// untouched.
func (f *WebFrontend) SetSettings(s ServeSettings) { f.cfg.Settings = &s }

// SettingsWriter is the write half of the settings pair (c_rek5gq),
// injected by servecli because this package never touches config.json.
// WriteSettings receives the raw JSON-RPC params object and owns
// EVERYTHING about it: the whitelist (-32602 for unknown keys, named),
// per-value validation, the unknown-key-preserving file write, and the
// live/restart classification. Coded failures come back as *rpc.Error
// (rpc.NewError passes errors.As through), so a rejected value reaches
// the page as -32602 with its reason rather than as an internal error.
type SettingsWriter interface {
	WriteSettings(params json.RawMessage) (SettingsWriteResult, error)
}

// SettingsWriteResult is the settings/set reply. Empty groups marshal
// as [] (the writers initialise them), so the page can iterate without
// nil checks.
//
//	applied — every whitelist key the call carried and wrote (deletions
//	          included: `applied` names the knob, not the disk byte)
//	live    — subset the NEXT message already sees (the `seek -p` child
//	          re-reads config.json at every spawn)
//	restart — subset only a `seek serve` restart picks up
type SettingsWriteResult struct {
	Applied []string `json:"applied"`
	Live    []string `json:"live"`
	Restart []string `json:"restart"`
}

// SetSettingsWriter injects the write half. Same pre-Run setter shape
// as SetSettings, and the same nil contract: a bare frontend answers
// settings/set -32603 instead of pretending it can write.
func (f *WebFrontend) SetSettingsWriter(w SettingsWriter) { f.cfg.SettingsWriter = w }

// RegisterSettingsMethods hangs the settings pair on reg (servecli
// calls it pre-Run — the §3.2 phase contract, same as the asset
// families and approval/*).
//
//	settings/get {} → {version, token_tail, default_provider, model,
//		           max_concurrency, yolo, web_addr, projects,
//	                   auto_compact}
//	settings/set {<whitelist keys>} → {applied, live, restart}
//
// settings/set's params are FLAT, dotted for nesting:
// {"model": "...", "auto_compact.at_tokens": 350000,
// "serve.max_concurrency": 6}. The whitelist and validation live in
// servecli (the config writer); this method is transport + injection.
func (f *WebFrontend) RegisterSettingsMethods(reg *rpc.Registry) {
	reg.Register("settings/get", func(_ context.Context, params json.RawMessage) (any, error) {
		// No params today; a body that is not an object is still a
		// client bug worth naming rather than ignoring.
		if len(strings.TrimSpace(string(params))) > 0 && string(params) != "null" {
			var probe map[string]any
			if err := json.Unmarshal(params, &probe); err != nil {
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
			}
		}
		if f.cfg.Settings == nil {
			return nil, rpc.Errorf(rpc.CodeInternalError, "serve settings unavailable on this frontend")
		}
		s := *f.cfg.Settings
		return struct {
			ServeSettings
			TokenTail string `json:"token_tail"`
		}{ServeSettings: s, TokenTail: f.tokenTail()}, nil
	})
	reg.Register("settings/set", func(_ context.Context, params json.RawMessage) (any, error) {
		if f.cfg.SettingsWriter == nil {
			// A frontend without the writer (a bare test/embedder frontend)
			// must say so, not half-succeed: the page then keeps its
			// read-only rendering instead of claiming a write landed.
			return nil, rpc.Errorf(rpc.CodeInternalError, "settings write unavailable on this frontend")
		}
		return f.cfg.SettingsWriter.WriteSettings(params)
	})
}
