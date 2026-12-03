package controlplane

// Card c_sbiect page contract (string pin over the embedded page, the
// markdown/usagebar precedent): the composer's model chip is a REAL
// button that reuses the #menu overlay as a third usage (a new overlay
// would be the fourth one the card forbids), reads its state back from
// /state so a refresh/restore keeps the choice, and writes through
// /rpc conv/model with an optimistic repaint.

import (
	"strings"
	"testing"
)

func TestWeb_PageModelChip(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		// a button, not the old span: clickable + listbox semantics
		`<button id="model-tag" type="button" aria-haspopup="listbox"`,
		// ellipsis truncation shape (chip = id + lane, capped width)
		`#model-tag > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap;`,
		// reuses the existing overlay — no second/third listbox id
		"menuCtx = 'models';",
		"menuItems = rows.map(r => ({",
		// current row is checkable
		`icon: (r.id && r.id === (model.binding || model.current)) ? 'check' : null,`,
		// the write method and the menu method
		"rpc('conv/model', { conv: CONV, model: id })",
		"rpc('conv/models', { conv: CONV })",
		// optimistic repaint before the response, correction after
		"model.binding = id;",
		"model.binding = r.model || id;",
		// the reload/refresh read-back path (/state) and the usage correction
		"model.binding = s.model || '';",
		"model.seen = u.model;",
		// chip opens the picker; blur must not kill the layer first
		"modelTag.addEventListener('click', () => { openModelPicker(); drawerClose(); });",
		"if (ev.relatedTarget === modelTag) return;",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("embedded page lost the c_sbiect model-chip piece %q", need)
		}
	}

	// The old shape must be gone: a plain span (unclickable) and the
	// narrow-screen rule that deleted the entry entirely.
	for _, gone := range []string{
		`<span id="model-tag" hidden></span>`,
		"#model-tag { display: none; }",
	} {
		if strings.Contains(page, gone) {
			t.Errorf("page still carries the retired model-tag shape %q (c_sbiect replaces it)", gone)
		}
	}

	// Exactly one listbox overlay: the model rows ride #menu, and no new
	// picker container was added.
	if n := strings.Count(page, `role="listbox"`); n != 1 {
		t.Errorf("role=listbox containers = %d, want 1 (the model picker must reuse #menu)", n)
	}
}

// The overlay's three usages must stay distinguishable: '/' and '@' set
// their own ctx, the model layer sets 'models', and updateMenu refuses to
// overwrite a live model layer.
func TestWeb_PageMenuUsagesStayDistinct(t *testing.T) {
	page := string(webPage)
	for _, need := range []string{
		"if (ctx === menuCtx) return;",
		"'slash|' + input.value",
		"'at|' + at.start + '|' + at.query",
		"if (menuCtx === 'models' && !menu.hidden) return;",
	} {
		if !strings.Contains(page, need) {
			t.Errorf("menu-usage dispatch piece %q missing", need)
		}
	}
}
