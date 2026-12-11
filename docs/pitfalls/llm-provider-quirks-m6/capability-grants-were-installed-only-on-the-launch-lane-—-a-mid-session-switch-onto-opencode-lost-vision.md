### Capability grants were installed only when the process LAUNCHED on OpenCode Go — a mid-session switch onto an opencode id silently lost vision
- **Saw**: `seek acp` (auto deepseek), `set_config_option("opencode:hy4-flash-free")` + PNG → "当前模型不支持图片输入", never sent; OK on `SEEK_ACP_PROVIDER=opencode`.
- **Why**: bootstrap gated on `provLabel == "OpenCode"` (pinning `acpModelMenu` to the compiled list), but `Snapshot.Install()` is the ONLY writer of `modalities.input` to `modelcap.SetVision`/`SetFiles` (catalogue-only ids: vision by grant only).
- **Fix**: `initCatalogueAtStartup(cfg)` seeds iff `laneHasCredential(cfg, "opencode")` — not per lane, not lazily (TUI `/model` misses it). `cmd/seek/catalogue_gate_test.go`; ACP-driven (c_nfeloo).
- **Lesson**: grants are MODEL+GATEWAY facts — gate on credential, not detected lane; the compiled fallback read as design. Open: `acpModelMenu` sets `currentValue` on any id match (shared ids show the later lane); requests obey `set_config_option`.
- **Refs**: `cmd/seek/main.go`, `internal/opencatalog/opencatalog.go`, `internal/modelcap/modelcap.go`, `docs/guide-vision.md`, `vision-capability-was-a-one-id-allow-list-…`
