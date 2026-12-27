package servecli

// The page's only source of model ids is modelcap's lane menu; keep no second
// model table.

import (
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/controlplane"
	"github.com/whyiyhw/seek/internal/modelcap"
	"github.com/whyiyhw/seek/internal/opencodeauth"
)

// settingsCatalog implements controlplane.SettingsCatalog.
type settingsCatalog struct{}

func newSettingsCatalog() controlplane.SettingsCatalog { return settingsCatalog{} }

// LaneCatalog reports every curated lane that currently has a
// credential, in modelcap's dropdown order, with its rows.
//
// config.Load is re-read per call (an error or an unreadable file
// degrades to "the env vars only" — the same tolerance config.KeyFor
// callers get elsewhere; a corrupt file is already fatal at serve
// startup, so this cannot mask a live problem).
func (settingsCatalog) LaneCatalog() []controlplane.LaneCatalog {
	cfg, _ := config.Load()
	out := make([]controlplane.LaneCatalog, 0, len(modelcap.Menus()))
	for _, m := range modelcap.Menus() {
		if !opencodeauth.LaneHasCredential(cfg, m.Lane) {
			continue
		}
		rows := make([]controlplane.LaneCatalogModel, 0, len(m.Rows))
		for _, r := range m.Rows {
			rows = append(rows, controlplane.LaneCatalogModel{ID: r.ID, Label: r.Label})
		}
		out = append(out, controlplane.LaneCatalog{Lane: m.Lane, Label: m.Label, Models: rows})
	}
	return out
}
