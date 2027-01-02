### Bubble Tea v2 migration: KeyMsg became an interface, paste became PasteMsg, teatest still pins v1
- **Saw**: v1.3.10 → charm.land/bubbletea/v2 (v2.0.8) broke every key-handling file: `msg.Type`/`msg.Runes`/`msg.Paste`/`tea.KeyCtrlC` gone, `View() string` → `View() tea.View`, upstream `teatest` refused to compile (go.mod pins v1.3.5).
- **Why**: v2 made `KeyMsg` an interface over `KeyPressMsg`/`KeyReleaseMsg`, deleted `tea.KeyCtrlX`, moved paste to `tea.PasteMsg`; teatest had no v2 release and one module graph cannot hold both versions.
- **Fix**: `View()` returns `tea.NewView(...)`, keys switch on `msg.String()`, paste moves to `case tea.PasteMsg` (drop paste branch in `normalizeControlRunes`), local teatest layer (~230 lines).
- **Lesson**: `msg.String()` keeps string keymaps compiling; check the test harness first (`teatest` lagging a major version blocks the whole bump).
- **Refs**: `internal/tui/teatest/`, `internal/tui/keynorm.go`, `internal/tui/update.go`, UPGRADE_GUIDE_V2.md in charm.land/bubbletea/v2
