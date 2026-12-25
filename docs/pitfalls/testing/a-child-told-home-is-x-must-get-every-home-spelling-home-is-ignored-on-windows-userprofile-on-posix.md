### A child told "home = X" needs every home spelling — `$HOME` is ignored on Windows, `%USERPROFILE%` on POSIX
- **Saw**: 夜间 CI（run 51686240035）windows 唯一失败 `TestProjectMDE2E_HomeFileNeverReachesThePrompt`：测试造假 home、只把 `HOME`/`SEEK_HOME` 指过去，断言门口 AGENTS.md 不进 prompt——Windows 上进了。同包单元测试早设了 `USERPROFILE`，e2e 漏了。
- **Why**: `projectmd.go` 用 `os.UserHomeDir()` 解析家目录，Windows 只读 `%USERPROFILE%`、忽略 `$HOME`；家目录停在 runner 的 `C:\Users\runneradmin`，`walk()` 的 `sameDir(dir, home)` 认不出 fixture 是边界 → 越过它。
- **Fix**: 两个 e2e env 构造器无条件设 `HOME`/`SEEK_HOME`/`USERPROFILE`（各平台只读其一，多设无害；`freshHomeEnv` 原先把真实 `USERPROFILE` 透传给「全新 home」子进程，同形）；新增 `home_env_test.go` 断言 env **切片**而非 `runtime.GOOS` 分支，任意宿主可红。c_vbjp3z。
- **Lesson**: 「假 HOME」先查被测二进制用哪个变量解析家目录，再逐平台补齐；`if GOOS=="windows"` 的断言等于把发现成本推给下一次夜间跑。
- **Refs**: `cmd/seek/projectmd_e2e_test.go` `projectMDE2EEnv`, `cmd/seek/freshhome_e2e_test.go` `freshHomeEnv`, `cmd/seek/home_env_test.go`, `internal/projectmd/projectmd.go` `homeDir`/`walk`, run 51686240035, 卡 c_vbjp3z
