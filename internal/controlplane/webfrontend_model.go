package controlplane

// Per-conversation model switch (card c_sbiect). The composer's model
// chip is the page's entry for "run THIS conversation on another model
// from now on"; two methods ride /rpc (whose §5.2 write gate — cookie
// alone drives nothing — already covers the route, so this file adds no
// second gate):
//
//	conv/models {"conv"?: "<browser conv id>"}    → {models: [{id, desc, lane}], current}
//	conv/model  {"conv"?: "...", "model": "<id>"} → {conv, model, lane}   (writes Binding.Model)
//
// Rows come from pricing's curated lane menus — the same one-slice-
// N-surfaces authority the TUI /model picker (internal/tui) and the ACP
// dropdown (cmd/seek) render — plus the first-tier lane defaults those
// slices don't repeat (deepseek-flash, already covered: v4-pro/glm-5.3
// come in with the Go pool and dedupe). No third table: when a
// settings/models method lands, curatedModelRows is the one seam to
// replace.
//
// Why the write takes a *BindingStore argument instead of using f.store:
// the frontend's own handle is the READ-ONLY one (Get for /state); the
// router's handle is the process's sole writer. Two BindingStore values
// carry independent mutexes, so a read-modify-write through the frontend
// handle could interleave with the router's session writeback and lose
// one of the two writes. servecli therefore hands this the ROUTER's
// store at assembly time — pre-Run, the §3.2 phase contract.
//
// Cross-lane ids are accepted, not gated: each row carries its lane
// label, and the child resolves its own provider (config
// default_provider / key auto-detect) exactly as before. An id belonging
// to a lane this process has no credential for answers an in-band
// upstream error — the honest shape (docs/pitfalls: a lone model id
// carries no lane), not a silent substitution.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/rpc"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// convModelRow is one menu row: the wire id, a short description
// (pricing's own label — nothing invented here) and the lane display
// label modelcap resolves for it ("" for an id no lane index knows).
type convModelRow struct {
	ID   string `json:"id"`
	Desc string `json:"desc,omitempty"`
	Lane string `json:"lane,omitempty"`
}

// curatedModelRows is the chip's menu: the DeepSeek lane's default first
// (the one a serve child resolves without any config override), then the
// Go pool, then the OpenDesign pool — deduplicated by id in that order,
// so a shared id keeps its first-tier-owner description.
func curatedModelRows() []convModelRow {
	seen := make(map[string]bool, len(pricing.OpenCodeGoModels)+len(pricing.OpenDesignModels)+1)
	out := make([]convModelRow, 0, len(seen)+1)
	add := func(id, desc string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		_, lane := modelcap.LaneOf(id)
		out = append(out, convModelRow{ID: id, Desc: desc, Lane: lane})
	}
	add(deepseek.ModelV41Flash, "1M ctx · DeepSeek 直连默认")
	for _, m := range pricing.OpenCodeGoModels {
		add(m.ID, m.Label)
	}
	for _, m := range pricing.OpenDesignModels {
		add(m.ID, m.Label)
	}
	return out
}

// modelIDMax bounds a wire model id. Real ids are ≤ 40 chars; the slack
// keeps vendor-qualified forms ("vendor/model") legal.
const modelIDMax = 96

// validModelID accepts the charset a model id can carry: letters, digits
// and -._:/ — no whitespace, no control characters, no prose. The id
// goes straight into the child's argv, so a blank or spaced value has to
// die here rather than reach `--model`.
func validModelID(s string) bool {
	if s == "" || len(s) > modelIDMax {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c == '-' || c == '.' || c == '_' || c == ':' || c == '/':
		default:
			return false
		}
	}
	return true
}

// convModelParams is the shared params shape. conv may be absent (the
// legacy default conv web:default, approval/list precedent); a
// present-but-invalid value is -32602.
type convModelParams struct {
	Conv  string `json:"conv"`
	Model string `json:"model"`
}

// resolveConv parses params (nil / empty / null all mean "absent") and
// resolves the conversation they address.
func resolveConv(params json.RawMessage) (ConvID, convModelParams, error) {
	var p convModelParams
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) > 0 && string(trimmed) != "null" {
		var probe map[string]any
		if err := json.Unmarshal(trimmed, &probe); err != nil {
			return "", p, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
		}
		if err := json.Unmarshal(trimmed, &p); err != nil {
			return "", p, rpc.Errorf(rpc.CodeInvalidParams, "invalid params: %v", err)
		}
	}
	if p.Conv == "" {
		return webConvID(), p, nil
	}
	if !validConvNative(p.Conv) {
		return "", p, rpc.Errorf(rpc.CodeInvalidParams,
			"invalid conv %q: 1–64 chars of [A-Za-z0-9._-]", truncateConv(p.Conv))
	}
	return NewConvID("web", p.Conv), p, nil
}

// RegisterConvModelMethods hangs the pair on reg (servecli calls it
// pre-Run, from servePlane where both the frontends and the router's
// binding store exist — the §3.2 phase contract).
func (f *WebFrontend) RegisterConvModelMethods(reg *rpc.Registry, store *BindingStore) {
	reg.Register("conv/models", func(_ context.Context, params json.RawMessage) (any, error) {
		conv, _, err := resolveConv(params)
		if err != nil {
			return nil, err
		}
		if store == nil {
			return nil, rpc.Errorf(rpc.CodeInternalError, "conversation model menu unavailable on this frontend")
		}
		rows := curatedModelRows()
		current := ""
		b, gerr := store.Get(conv)
		if gerr != nil && !errors.Is(gerr, ErrBindingNotFound) {
			return nil, rpc.Errorf(rpc.CodeInternalError, "read binding: %v", gerr)
		}
		if gerr == nil {
			current = b.Model
		}
		// A freeform override the curated menu doesn't carry still shows up
		// (and stays checkable) instead of silently vanishing from the
		// picker.
		if current != "" {
			listed := false
			for _, r := range rows {
				if r.ID == current {
					listed = true
					break
				}
			}
			if !listed {
				_, lane := modelcap.LaneOf(current)
				rows = append(rows, convModelRow{ID: current, Desc: "当前（自由指定）", Lane: lane})
			}
		}
		return map[string]any{"models": rows, "current": current}, nil
	})

	reg.Register("conv/model", func(_ context.Context, params json.RawMessage) (any, error) {
		conv, p, err := resolveConv(params)
		if err != nil {
			return nil, err
		}
		if !validModelID(p.Model) {
			return nil, rpc.Errorf(rpc.CodeInvalidParams,
				"invalid model id %q: 1–%d chars of [A-Za-z0-9._:-/], no whitespace", truncateConv(p.Model), modelIDMax)
		}
		if store == nil {
			return nil, rpc.Errorf(rpc.CodeInternalError, "conversation model writes unavailable on this frontend")
		}
		b, err := store.SetModel(conv, p.Model)
		if err != nil {
			if errors.Is(err, ErrBindingNotFound) {
				return nil, rpc.Errorf(rpc.CodeInvalidParams,
					"conversation %s has no binding — bind a workspace first", conv)
			}
			return nil, rpc.Errorf(rpc.CodeInternalError, "write model: %v", err)
		}
		_, lane := modelcap.LaneOf(b.Model)
		return map[string]any{"conv": string(b.ConvID), "model": b.Model, "lane": lane}, nil
	})
}
