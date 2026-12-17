package servecli

// settings/set — the config WRITE face behind the web settings panel
// (card c_rek5gq; the panel UI is its own card). The read half
// (`settings/get`) and the method table live in
// internal/controlplane/webfrontend_settings.go; THIS file owns the
// whitelist, the per-value validation and the file write, because
// controlplane deliberately never reads or writes config.json. servecli
// injects it at frontend construction (SetSettingsWriter), the same
// pre-Run setter shape as SetSettings.
//
// THE ONE INVARIANT (also stated in the frontend file): the write must
// not eat unknown keys. `config.Load` unmarshals into config.Config, so
// every key this version has no field for — a user's hand-written knob,
// a key a later version wrote — is invisible to it and would vanish on
// a Load→Save round-trip. So the write rides config.UpdateRaw: the file
// is read as map[string]json.RawMessage, only whitelisted keys (and
// only their own sub-keys inside `serve` / `auto_compact`) are
// touched, and everything else is written back verbatim. The atomic
// tmp+rename at 0600 is config.Save's own body — not a second
// implementation.
//
// Effect classification (what the page's hints are built on):
//
//	live    default_provider / model / temperature / auto_compact —
//	        the `seek -p` child the plane spawns for each message
//	        re-reads config.json at startup, so the next message
//	        already sees it.
//	restart serve.max_concurrency / serve.yolo / serve.web_addr /
//	        serve.projects — the RUNNING `seek serve` read these once
//	        at startup.
//
// auto_compact — a correction future readers will otherwise mis-fix: this
// key was ALREADY in the live group (c_rek5gq) and card c_to53xf did NOT
// move it here; there was never a "tui_only" group in the code, only a
// behavioural claim in docs/guide-budget.md §2.5 that held until that card.
// The trigger used to be judged at a turn end only the interactive TUI has,
// so a web conversation honoured the write (`live` was true about the WRITE)
// and never fired it (`live` was false about the EFFECT). The print/json
// lane now has the equivalent judgement point (process end — the answer is
// already out, the last turn is final), and `seek -p … --json` IS what serve
// spawns, so the existing classification became true for auto_compact too.
// Nothing here changed to achieve that. ACP compacts too, in place at a
// completed turn's end (cmd/seek/acp_compact.go), but it reads config once
// at lane start, so for an already-running `seek acp` a write here is a
// restart-class change (docs/guide-budget.md §2.5).
//
// `live` is real, not a promise: the planner does NOT hoist config
// `model` / `temperature` onto the child argv (c_rek5gq rework). The old
// executor carried the serve process's startup snapshot as --model /
// --temperature, which shadowed any later write until a serve restart —
// the classification said "next message" while the flag said "startup".
// The only argv-level model knob left is the per-binding composer chip
// (ExecRequest.Model), which is a different thing: it OVERRIDES, it does
// not snapshot.
//
// Accepted semantic consequence of losing the config flag: `-resume` on
// a conversation that has a saved model keeps that model — cmd/seek's
// ladder is flag > loaded session.Model > config.model > lane default,
// and no flag is passed. So the panel's "model" row is precisely the
// **default for NEW conversations**; an existing conversation's model is
// switched by the composer's chip (a binding-level --model). Stated in
// webfrontend_settings.go's live-group comment and in the config key
// table (docs/guide-config.md) so the page's wording cannot overpromise.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/controlplane"
	"github.com/whyiyhw/seek/internal/rpc"
)

// settingsWriteKeys is THE whitelist (wire format: a key outside this
// list is -32602 and named back to the caller, never silently ignored).
// Params are FLAT with dots for nesting — {"model":"x",
// "auto_compact.at_tokens":350000, "serve.max_concurrency":6} — so the
// whole call is one object the caller can build without nesting rules.
var settingsWriteKeys = []string{
	"auto_compact.at_fraction",
	"auto_compact.at_tokens",
	"default_provider",
	"model",
	"serve.max_concurrency",
	"serve.projects",
	"serve.web_addr",
	"serve.yolo",
	"temperature",
}

// settingsLiveKeys / settingsRestartKeys are the reply's two groups.
// Kept next to the whitelist so a key added above cannot silently
// belong to neither: TestSettingsSet_LiveRestartGroups pins the
// partition against settingsWriteKeys.
var (
	settingsLiveKeys    = []string{"auto_compact.at_fraction", "auto_compact.at_tokens", "default_provider", "model", "temperature"}
	settingsRestartKeys = []string{"serve.max_concurrency", "serve.projects", "serve.web_addr", "serve.yolo"}
)

// settingsWriter implements controlplane.SettingsWriter. Stateless —
// everything it needs (the file path) resolves at call time from the
// same env ladder config.Path uses, which is what lets one wiring serve
// the real ~/.seek and a test's SEEK_HOME.
type settingsWriter struct{}

// newSettingsWriter is the constructor servecli hands to the frontend.
func newSettingsWriter() controlplane.SettingsWriter { return settingsWriter{} }

// maxServeConcurrency mirrors the executor's sane ceiling for the
// config knob. The executor itself accepts anything > 0 (that was the
// hand-edit contract); the WRITE face is where a bound belongs, because
// this is the surface a mis-typed number reaches.
const maxServeConcurrency = 16

// The auto_compact floor is config's own (config.MinAutoCompactTokens) —
// a lookalike const here would be a second number to keep in step. This
// alias is also what lets a reader see the dependency in one grep.
const minSettingsAutoCompactTokens = config.MinAutoCompactTokens

// WriteSettings validates, writes and classifies one settings/set call.
// Validation runs BEFORE the write, and the write itself aborts on any
// error inside its callback, so a rejected call leaves the file
// byte-for-byte untouched (acceptance b/c).
func (settingsWriter) WriteSettings(params json.RawMessage) (controlplane.SettingsWriteResult, error) {
	out := controlplane.SettingsWriteResult{
		Applied: []string{},
		Live:    []string{},
		Restart: []string{},
	}
	trimmed := strings.TrimSpace(string(params))
	if trimmed == "" || trimmed == "null" {
		return out, rpc.Errorf(rpc.CodeInvalidParams,
			"no settings given; writable keys: %s", strings.Join(settingsWriteKeys, ", "))
	}
	var given map[string]json.RawMessage
	if err := json.Unmarshal(params, &given); err != nil {
		return out, rpc.Errorf(rpc.CodeInvalidParams, "params must be an object of settings: %v", err)
	}
	if len(given) == 0 {
		return out, rpc.Errorf(rpc.CodeInvalidParams,
			"no settings given; writable keys: %s", strings.Join(settingsWriteKeys, ", "))
	}

	// Unknown keys: refused by name, never ignored (the whole point —
	// a caller typo must be visible, and a newer/other tool's key must
	// not be half-written).
	var unknown []string
	for k := range given {
		if !writableSettingKey(k) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return out, rpc.Errorf(rpc.CodeInvalidParams,
			"unknown setting(s): %s — writable keys: %s",
			strings.Join(unknown, ", "), strings.Join(settingsWriteKeys, ", "))
	}

	var edits []func(map[string]json.RawMessage) error
	for _, key := range settingsWriteKeys { // whitelist order → stable reply
		raw, ok := given[key]
		if !ok {
			continue
		}
		edit, err := planSetting(key, raw)
		if err != nil {
			return out, rpc.Errorf(rpc.CodeInvalidParams, "%s: %v", key, err)
		}
		edits = append(edits, edit)
		out.Applied = append(out.Applied, key)
		if isLiveSetting(key) {
			out.Live = append(out.Live, key)
		} else {
			out.Restart = append(out.Restart, key)
		}
	}

	if err := config.UpdateRaw(func(obj map[string]json.RawMessage) error {
		for _, edit := range edits {
			if err := edit(obj); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return out, rpc.Errorf(rpc.CodeInternalError, "write config: %v", err)
	}
	return out, nil
}

func writableSettingKey(k string) bool {
	for _, w := range settingsWriteKeys {
		if w == k {
			return true
		}
	}
	return false
}

func isLiveSetting(k string) bool {
	for _, w := range settingsLiveKeys {
		if w == k {
			return true
		}
	}
	return false
}

// planSetting turns one whitelisted value into an edit over the raw
// config object. A nil value in editTop/editSection means "remove the
// key" (clear → default), the spelling the protocol uses for null/0/"".
func planSetting(key string, raw json.RawMessage) (func(map[string]json.RawMessage) error, error) {
	switch key {
	case "default_provider":
		s, clear, err := clearableString(raw)
		if err != nil {
			return nil, err
		}
		if clear || s == "" {
			return editTop(key, nil), nil
		}
		if !config.IsProviderLane(s) {
			return nil, fmt.Errorf("%q is not a provider lane; valid: %s", s, strings.Join(config.ProviderLanes, ", "))
		}
		return editTop(key, mustMarshalJSON(s)), nil

	case "model":
		s, clear, err := clearableString(raw)
		if err != nil {
			return nil, err
		}
		if clear || strings.TrimSpace(s) == "" {
			return editTop(key, nil), nil
		}
		// No model-id validation: freeform ids are a lane's own
		// namespace (the ACP gate's documented escape hatch), and a
		// wrong id is the child's error to report, not a shape error
		// here.
		return editTop(key, mustMarshalJSON(strings.TrimSpace(s))), nil

	case "temperature":
		// "Empty" is the clear spelling, in both forms a caller may send:
		// JSON null (the protocol's own "unset") and the empty string (what
		// a blanked text input posts). Clearing means NO temperature key on
		// the wire — the prefix-cache contract — not a 0.
		if isJSONNull(raw) || strings.TrimSpace(string(raw)) == `""` {
			return editTop("temperature", nil), nil
		}
		var v float64
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("must be a number in [0,2] (or null to send no temperature key)")
		}
		if v < 0 || v > 2 {
			return nil, fmt.Errorf("%v out of range — must be in [0,2], or null for no temperature key", v)
		}
		return editTop("temperature", mustMarshalJSON(v)), nil

	case "auto_compact.at_tokens":
		if isJSONNull(raw) {
			return editSection("auto_compact", "at_tokens", nil), nil
		}
		n, err := decodeInt(raw)
		if err != nil {
			return nil, err
		}
		switch {
		case n == 0:
			return editSection("auto_compact", "at_tokens", nil), nil
		case n < minSettingsAutoCompactTokens:
			return nil, fmt.Errorf("%d is below the floor — use >= %d tokens (or 0/null to disable)", n, minSettingsAutoCompactTokens)
		}
		return editSection("auto_compact", "at_tokens", mustMarshalJSON(n)), nil

	case "auto_compact.at_fraction":
		if isJSONNull(raw) {
			return editSection("auto_compact", "at_fraction", nil), nil
		}
		var v float64
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("must be a number in (0,1] (or 0/null to disable)")
		}
		switch {
		case v == 0:
			return editSection("auto_compact", "at_fraction", nil), nil
		case v < 0 || v > 1:
			return nil, fmt.Errorf("%v out of range — a fraction of the model window must be in (0,1]", v)
		}
		return editSection("auto_compact", "at_fraction", mustMarshalJSON(v)), nil

	case "serve.max_concurrency":
		if isJSONNull(raw) {
			return editSection("serve", "max_concurrency", nil), nil
		}
		n, err := decodeInt(raw)
		if err != nil {
			return nil, err
		}
		switch {
		case n == 0:
			return editSection("serve", "max_concurrency", nil), nil
		case n < 1 || n > maxServeConcurrency:
			return nil, fmt.Errorf("%d out of range — 1..%d, or 0 for the executor default", n, maxServeConcurrency)
		}
		return editSection("serve", "max_concurrency", mustMarshalJSON(n)), nil

	case "serve.yolo":
		if isJSONNull(raw) {
			return editSection("serve", "yolo", nil), nil
		}
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, fmt.Errorf("must be true or false")
		}
		if !b { // false is the zero value — drop the key rather than write it
			return editSection("serve", "yolo", nil), nil
		}
		return editSection("serve", "yolo", mustMarshalJSON(true)), nil

	case "serve.web_addr":
		s, clear, err := clearableString(raw)
		if err != nil {
			return nil, err
		}
		if clear || s == "" {
			return editSection("serve", "web_addr", nil), nil
		}
		// Same gate the listen uses (controlplane.CheckWebAddr) — a
		// write must not accept an address `seek serve` would refuse,
		// and a second copy here would drift from that one.
		if err := controlplane.CheckWebAddr(s); err != nil {
			return nil, err
		}
		return editSection("serve", "web_addr", mustMarshalJSON(s)), nil

	case "serve.projects":
		if isJSONNull(raw) {
			return editSection("serve", "projects", nil), nil
		}
		var dirs []string
		if err := json.Unmarshal(raw, &dirs); err != nil {
			return nil, fmt.Errorf("must be an array of absolute directory paths (or null to clear)")
		}
		for _, d := range dirs {
			if !filepath.IsAbs(d) {
				return nil, fmt.Errorf("%q is not an absolute path", d)
			}
			st, err := os.Stat(d)
			if err != nil || !st.IsDir() {
				return nil, fmt.Errorf("%q is not an existing directory", d)
			}
		}
		if len(dirs) == 0 {
			return editSection("serve", "projects", nil), nil
		}
		return editSection("serve", "projects", mustMarshalJSON(dirs)), nil
	}
	// Unreachable: writableSettingKey gated the call.
	return nil, fmt.Errorf("not writable")
}

// editTop sets (v != nil) or removes (v == nil) one top-level key.
func editTop(key string, v json.RawMessage) func(map[string]json.RawMessage) error {
	return func(obj map[string]json.RawMessage) error {
		if v == nil {
			delete(obj, key)
			return nil
		}
		obj[key] = v
		return nil
	}
}

// editSection sets/removes key INSIDE section, preserving every other
// sub-key of that section verbatim (the unknown-key invariant one level
// down: a serve section carrying keys this version doesn't know keeps
// them). An emptied section is removed whole, so a cleared knob never
// leaves `"serve": {}`.
func editSection(section, key string, v json.RawMessage) func(map[string]json.RawMessage) error {
	return func(obj map[string]json.RawMessage) error {
		m := map[string]json.RawMessage{}
		if prev, ok := obj[section]; ok && !isJSONNull(prev) {
			if err := json.Unmarshal(prev, &m); err != nil {
				return fmt.Errorf("%s section is not a JSON object", section)
			}
			if m == nil {
				m = map[string]json.RawMessage{}
			}
		}
		if v == nil {
			delete(m, key)
		} else {
			m[key] = v
		}
		if len(m) == 0 {
			delete(obj, section)
			return nil
		}
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		obj[section] = b
		return nil
	}
}

// isJSONNull reports a literal JSON null (the protocol's "clear").
func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// clearableString decodes a string value; null means "clear" (clear
// true, s empty).
func clearableString(raw json.RawMessage) (s string, clear bool, err error) {
	if isJSONNull(raw) {
		return "", true, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false, fmt.Errorf("must be a string (or null to clear)")
	}
	return s, false, nil
}

// decodeInt decodes an integer-only JSON number (1000.5 is a client
// bug, not a token count).
func decodeInt(raw json.RawMessage) (int, error) {
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("must be an integer")
	}
	i, err := n.Int64()
	if err != nil {
		return 0, fmt.Errorf("%s is not an integer", n.String())
	}
	return int(i), nil
}

// mustMarshalJSON encodes a validated value. Encoding a string/int/float
// slice cannot fail; a panic here would mean a type cannot be encoded
// as JSON, which is impossible for these.
func mustMarshalJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("servecli: settings value %T cannot marshal: %v", v, err))
	}
	return b
}
