### sentinel 文件证不了被允许的命令跑过
- **Saw**: hooks-deny untrusted 臂 sentinel 断言三条 bash 全跑，实得 `s1=0 s2=0 s3=1`。
- **Why**: `git clean -fdx` 真跑会删同 workspace 的 s1/s2；sentinel 只证跑完还在。
- **Fix**: 改数 `tool_end` 里 `$ ` 开头的 bash 结果 == 3。
- **Lesson**: 有副作用的允许命令用工具结果行当凭证，不用文件。
- **Refs**: `eval/cases/hooks-deny/runner.sh`
