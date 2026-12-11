### Out-of-process execution bypasses the child-env scrub: rebuild it with env -i or run locally
- **Saw**: bash 外委到 ACP 客户端终端后（c_jvz5cu 首轮），`terminal/create` 直接交出 `/bin/sh -c <命令>`，模型跑 `printenv DEEPSEEK_API_KEY` 原样打出密钥；本地路径看不到。
- **Why**: 凭证擦除做在进程边界上（本地 `cmd.Env = childenv.Sanitized(...)`）。外委后起终端的是客户端，用它自己的环境（Paseo 0.19.1 叠在 daemon 环境上），`terminal/create` 的 `env` 只能追加/覆盖、删不掉。守卫仍在 seek 侧，唯独环境跟着执行地点搬走了。
- **Fix**: `RunnerRequest.Env` 交出 childenv 清单（契约：命令看到的环境恰好是它，否则 handled=false）；ACP runner 包成 `<env 绝对路径> -i -- KEY=VAL … /bin/sh -c <原命令>`；做不到等价就不外委——Windows（无 `env -i`）、找不到 `env`、`Env` 未声明或含非法 UTF-8（JSON 改写成 U+FFFD）、带 OS sandbox 的工具，全部回退本地。测试断言两条路径 `env` 输出逐字节相同。
- **Lesson**: 把执行搬出进程的缝，逐项核对本地在进程边界做的事（环境、cwd、stdin、进程组、jail），搬不走就在缝上重建或拒绝外委。验收测等价（对比 `env` 输出），不测「某密钥不见了」——后者只覆盖想得到的名字。
- **Refs**: `internal/tools/bash/bash.go`（`RunnerRequest.Env`）、`cmd/seek/acp_terminal.go`（`terminalArgv`/`delegableEnv`）、`cmd/seek/acp_terminal_test.go`（`…CannotSeeCredentials`）、`internal/childenv/childenv.go`、`docs/guide-zed.md` §5.9
