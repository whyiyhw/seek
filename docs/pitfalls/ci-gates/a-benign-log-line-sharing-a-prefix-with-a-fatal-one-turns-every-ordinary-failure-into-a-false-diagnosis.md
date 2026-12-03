### A benign log line sharing a prefix with a fatal one turns every ordinary failure into a false diagnosis
- **Saw**: seek 的 runner 失败检测靠子串匹配 `"seek sandbox:"`——安全只因为 `internal/sandbox/sandbox_linux.go` 里每行都以 `os.Exit(127)` 结束。
- **Why**: dsh 踩过（postmortem 0004）：launcher 成功时打 `landlock-run: partial enforcement (older Landlock ABI)`，分类器却用 `landlock-run:` 前缀 + 任意非零退出匹配——ripgrep 的 exit 1（无匹配=成功）被报成 sandbox 失败，`glob`/`grep` 在旧 ABI 主机上全坏。
- **Fix**: 逐行匹配 runner 标记，先减去精确比对的 `benignSandboxNotices`（前缀判断会重新引入歧义）；该表为空，新增 informational 的 `seek sandbox:` 行必须同改注册（`TestDiagnoseSandbox_BenignNoticeIsNotRunnerFailure`）。
- **Lesson**: fatal 与 informational 行共享前缀就是歧义——显式减掉 informational，按行作用域匹配。dsh 用 exit 125 专表 launcher 失败，seek 复用 127 + 标记，判别力弱一档。
- **Refs**: `internal/tools/bash/sandboxhint.go:benignSandboxNotices`, `internal/tools/bash/sandboxhint_test.go`, dsh `docs/postmortem/0004-landlock-partial-notice-misclassified-child-failures.md`
