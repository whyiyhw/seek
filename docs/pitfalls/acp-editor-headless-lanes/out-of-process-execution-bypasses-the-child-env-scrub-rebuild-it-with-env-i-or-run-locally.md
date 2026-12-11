### Out-of-process execution bypasses the child-env scrub: rebuild it with env -i or run locally
- **Saw**: bash 外委 ACP 客户端终端（c_jvz5cu）后 `terminal/create` 交出 `/bin/sh -c <命令>`，`printenv DEEPSEEK_API_KEY` 打出密钥；本地无此事。
- **Why**: 擦除在本地进程边界（`cmd.Env = childenv.Sanitized(...)`）；外委后客户端用自身环境起终端（Paseo 0.19.1 叠 daemon 环境），`terminal/create` 的 `env` 只能加改、删不掉。
- **Fix**: `RunnerRequest.Env` 交出 childenv 清单（命令所见恰为它，否则 handled=false）；包成 `<env 绝对路径> -i -- KEY=VAL … /bin/sh -c <原命令>`；不能等价即本地跑：Windows（无 `env -i`）、无 `env`、`Env` 缺或非法 UTF-8、带 OS sandbox。测试断言两路 `env` 输出逐字节同。
- **Lesson**: 执行搬出进程，逐项核对边界职责（环境、cwd、stdin、进程组、jail），搬不走就重建或不外委；测等价，不测「某密钥不见」。
- **Refs**: `internal/tools/bash/bash.go`、`cmd/seek/acp_terminal.go`、`cmd/seek/acp_terminal_test.go`、`internal/childenv`、`docs/guide-zed.md` §5.9
