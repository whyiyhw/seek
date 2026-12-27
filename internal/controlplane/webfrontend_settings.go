// webfrontend_settings.go

package controlplane

// THE ONE INVARIANT the write path exists to keep: it must not eat unknown
// keys. Loading the file into config.Config and saving it back would silently
// drop every key this version has no struct field for — a user's hand-written
// knob, a key a future seek version wrote — so the writer reads the file as
// map[string]json.RawMessage, changes only the keys it was asked to change,
// and writes the whole map back (config.UpdateRaw; the atomic tmp+rename +
// 0600 body is shared with config.Save).

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/whyiyhw/seek/internal/rpc"
)

// Empty strings are meaningful: DefaultProvider empty = the child seek
// resolves the provider from the keys present (cmd/seek's auto ladder); Model
// empty = no `model` key in the config file, the subprocess uses its lane
// default (config `model` is projected since c_c2hckz).
//
// Temperature is a pointer for the prefix-cache contract: nil = no
// `temperature` key in the config file, and the child sends no temperature
// field — NOT zero. The page's empty input round-trips as null into
// settings/set, which deletes the key.
type ServeSettings struct {
	Version             string   `json:"version"`
	DefaultProvider     string   `json:"default_provider"`
	Model               string   `json:"model"`
	Temperature         *float64 `json:"temperature,omitempty"`
	MaxConcurrency      int      `json:"max_concurrency"`
	Yolo                bool     `json:"yolo"`
	WebAddr             string   `json:"web_addr"`
	Projects            []string `json:"projects"`
	AutoCompactTokens   int      `json:"auto_compact_tokens"`   // at_tokens; 0 = unset
	AutoCompactFraction float64  `json:"auto_compact_fraction"` // at_fraction; 0 = unset
}

// LaneCatalogModel is one row of the settings panel's model dropdown:
// the wire model id plus its short human label.
type LaneCatalogModel struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// LaneCatalog is one credentialed lane's dropdown rows
// (settings/models). servecli builds it from modelcap's curated menus —
// the SAME table the ACP dropdown renders — filtered by credential
// presence, so the page never invents a lane or a model.
type LaneCatalog struct {
	Lane   string             `json:"lane"`
	Label  string             `json:"label"`
	Models []LaneCatalogModel `json:"models"`
}

// Injected by servecli for the same reason the writer is — this package never
// reads config.json or the credential store.
type SettingsCatalog interface {
	LaneCatalog() []LaneCatalog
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

// Call before Run: the handler table is built inside Run, so no request can
// race a field written earlier.
func (f *WebFrontend) SetSettings(s ServeSettings) { f.cfg.Settings = &s }

// SetSettingsProjector installs the live re-projection behind settings/get:
// servecli points it at config.json so a settings/set is visible on the next
// read.
func (f *WebFrontend) SetSettingsProjector(p func() (ServeSettings, error)) {
	f.cfg.SettingsProjector = p
}

// WriteSettings receives the raw JSON-RPC params object and owns EVERYTHING
// about it: the whitelist (-32602 for unknown keys, named), per-value
// validation, the unknown-key-preserving file write, and the live/restart
// classification. Coded failures come back as *rpc.Error (rpc.NewError passes
// errors.As through), so a rejected value reaches the page as -32602 with its
// reason rather than as an internal error.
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

// SetSettingsCatalog injects the credentialed-lane/model menu behind
// settings/models. Same pre-Run shape and nil contract.
func (f *WebFrontend) SetSettingsCatalog(c SettingsCatalog) { f.cfg.SettingsCatalog = c }

// settings/set's params are FLAT, dotted for nesting: {"model": "...",
// "auto_compact.at_tokens": 350000, "serve.max_concurrency": 6}.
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
		if f.cfg.SettingsProjector != nil {
			// This is the "write then read back" honesty the panel's rollback
			// check rides; a cached snapshot would answer the stale value.
			s, err := f.cfg.SettingsProjector()
			if err != nil {
				return nil, rpc.Errorf(rpc.CodeInternalError, "read serve settings: %v", err)
			}
			return struct {
				ServeSettings
				TokenTail string `json:"token_tail"`
			}{ServeSettings: s, TokenTail: f.tokenTail()}, nil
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
			return nil, rpc.Errorf(rpc.CodeInternalError, "settings write unavailable on this frontend")
		}
		return f.cfg.SettingsWriter.WriteSettings(params)
	})
	reg.Register("settings/models", func(_ context.Context, params json.RawMessage) (any, error) {
		if len(strings.TrimSpace(string(params))) > 0 && string(params) != "null" {
			var probe map[string]any
			if err := json.Unmarshal(params, &probe); err != nil {
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
			}
		}
		if f.cfg.SettingsCatalog == nil {
			return nil, rpc.Errorf(rpc.CodeInternalError, "settings catalog unavailable on this frontend")
		}
		lanes := f.cfg.SettingsCatalog.LaneCatalog()
		if lanes == nil {
			lanes = []LaneCatalog{}
		}
		return struct {
			Lanes []LaneCatalog `json:"lanes"`
		}{Lanes: lanes}, nil
	})
}
