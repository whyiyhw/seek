<!-- pitfalls-absorbed: original-section: filesystem -->
### [已吸收] O_APPEND|O_CREATE doesn't create the parent dir — a lazy-mkdir sibling silently lost the first rows
- **Saw**: billing ledger (`<serve>/voice-usage.jsonl`) opens `O_APPEND|O_CREATE|O_WRONLY`; fresh host (`~/.seek/serve/` unwritten): first append → ENOENT, swallowed as stderr WARN; spend recorded, row lost.
- **Why**: `O_CREATE` makes the FILE, not parent dirs; worked only via sibling `BindingStore.saveLocked` MkdirAll's the dir — `/bind`-ed hosts got rows, pre-bind paths (cron broadcast) didn't.
- **Fix**: `appendVoiceUsageLine` (`internal/controlplane/voiceusage.go`, both TTS/ASR lanes) MkdirAll's `filepath.Dir(path)` at 0o700 (binding store's mode; env file holds creds) first; `TestAppendVoiceUsageLine_CreatesParentDir` (nested path); c_yc2thl.
- **Lesson**: a best-effort append-only log must own its parent-dir creation — not another component's side effect.
- **Refs**: `internal/controlplane/speaker.go`, `internal/controlplane/voicefrontend.go`, `internal/controlplane/bindings.go`
- **已吸收**: 同根合并进 `write-paths-must-own-their-parent-dir-creation-—-fresh-home-lost-the-first-write.md`（2026-12-19；本条为该根因下的一个症状，细节保留在此） → `docs/pitfalls/filesystem/write-paths-must-own-their-parent-dir-creation-—-fresh-home-lost-the-first-write.md`
