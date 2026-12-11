### 多 GOOS 仓里 `deadcode` 只按当前 GOOS 扫描 — build-tag 下 live 的符号会被报成死码
- **Saw**: 减法卡 c_bufwel 第 6 刀（2026-11-24）`go tool deadcode` 把 `routines.noopNotifier` 判为候选；实为 linux / windows 下 `DefaultNotifier` 的 live 实现，darwin 看不到。`tools/bash` 的 `bash_{unix,windows}.go`/`proc_{linux,other_unix}.go` 同为候选。
- **Why**: `deadcode` 一次只覆盖一个 `GOOS/GOARCH`；`//go:build linux`/`windows`/`!darwin && !linux && !windows` 变体及引用都不在 darwin 包，符号无入边即报 unreachable。
- **Fix**: 不删——`GOOS=linux`/`windows` `go build ./...` 全过，`grep -rn "noopNotifier" --include="*.go" internal/` 三处非测试引用分属三变体。
- **Lesson**: 候选落在 `//go:build` 分派的多文件包，先 grep 全部变体再各 GOOS build；复扫须在 host 构建传 `GOOS=x`（`GOOS=x go tool deadcode` 连工具也按目标编译，exec format error）。
- **Refs**: `internal/routines/notify{,_linux,_windows,_other}.go`、`docs/notes-slim-candidates-2026-11.md`（`sandbox.Wrap` 同族）、c_bufwel / c_fpnlir
