### Windows file URI host carries the drive or UNC server — url.Path alone re-roots the file
- **Saw**: on Windows an injected `resource_link` rendered as `@\Users\…\a.go`, not the cwd-relative `@a.go`.
- **Why**: `parseFileURI` used only `u.Path`. `file://C:/x` parses with Host `C:`, and `file://srv/share/x` (UNC) with Host `srv`; dropping the host re-roots the path on the current drive. Only `file:///C:/x` and VS Code's `file:///c%3A/x` keep the drive in the path.
- **Fix**: `fileURIPath` folds a drive-letter host or a non-localhost host (as `//srv/share`) back into the path on Windows. The test also built the bad form (`"file://"+ToSlash(p)`); it now uses `uriOf`.
- **Lesson**: on Windows the authority of a file URI is part of the path.
- **Refs**: `internal/acp/resource.go`, `TestFileURIPath`
