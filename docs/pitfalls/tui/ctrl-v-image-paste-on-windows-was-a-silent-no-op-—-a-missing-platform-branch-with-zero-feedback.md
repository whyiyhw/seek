### Ctrl+V image paste on Windows was a silent no-op — a missing platform branch with zero feedback
- **Saw**: Windows Ctrl+V of a screenshot: no `📋 image` marker, no error; text paste worked.
- **Why**: `clipimage.defaultGrabCommand` had `darwin`/`linux` and a bare `default: return nil`; Windows got `ErrNoGrabber`, swallowed by `tryClipboardPaste` before `clipboard.ReadAll()` — an image-only clipboard has no TEXT → "not handled".
- **Fix**: `windows` branch (PowerShell+WinForms `Clipboard::GetImage()`; table returns `(argv, outEnv)`); `defaultGrabCommandFor(goos)` for testable branches; gated e2e `SEEK_CLIPIMAGE_E2E=1` (PNG magic, 3s TUI budget); `ErrNoGrabber` text fixed: only `SEEK_CLIPBOARD_IMAGE_CMD` is wired, not `imagepaste.command`.
- **Lesson**: a no-op fallback needs a signal — silent failure looks like "never built"; test per-OS branches via a goos parameter, not `runtime.GOOS` (invisible to green Linux/macOS CI).
- **Refs**: `internal/clipimage/clipimage.go:defaultGrabCommandFor`,`internal/tui/paste.go:tryClipboardPaste`,`internal/clipimage/e2e_windows_test.go`,`docs/guide-windows.md`
