### A sentinel file cannot prove an allowed command ran — one of the allowed commands can delete it
- **Saw**: hooks-deny 的 untrusted 臂断言「三条 bash 都跑了」用 sentinel 文件（`echo ran > s2 && git clean -fdx`），结果 `s1=0 s2=0 s3=1`：s1/s2 消失了。
- **Why**: 规则一旦不生效，`git clean -fdx` 真的执行——它把同一 workspace 里先前写下的 s1/s2 删掉，`s3` 又活了下来（在 s3 之后没命令删它）。sentinel 证明的是「跑完后文件还在」，不是「命令被执行过」。
- **Fix**: 该臂改从 `tool_end` 结果判定：`bash` 的成功结果以 `$ ` 头开始（`formatResult`），数 `startswith("$ ")` 的 tool_end == 3；被拒的结果是 `denied by hooks.toml …`，不进这个计数。trusted 臂仍用 sentinel（被拒的命令根本没执行，文件不会被删）。
- **Lesson**: 在「允许后命令有副作用」的对照臂里，别用会被后续允许命令破坏的文件当执行凭证——用工具结果行本身（`$ ` 头 / exit 段）那份不受副作用影响的记录。
- **Refs**: `eval/cases/hooks-deny/runner.sh`,`internal/tools/bash/bash.go:formatResult`
