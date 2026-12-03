### 成功路径上的 [hint:] 提示不教学——40 会话实测 3,871 次触发、0 效果，删掉 67% 换成一次性限流
- **Saw**: bash 成功后追加 `[hint: …]` 指向专用工具。40 会话 6,474 次调用触发 3,871 次、410,967 字节（占工具结果 3.1%）。下一跳照办率：grep 1,447 → 0.6%、git 841 → 1.3%、list_dir 291 → 0%、find 14 → 0%；read 13.3% 对无提示基线 12.7%。
- **Why**: denial hint 承重，成功命令的不承重——提示落在结果尾部，选型由任务语义定。
- **Fix**: 删 grep / git / list_dir / find（2,593 次触发 = 67%）；read 与 cd 改每会话每类一次限流（`internal/tools/bash/advisory.go`，nil limiter = 不限流），被删类别由 `TestBashAdvisory_DeletedClassesStayDeleted` 钉死。
- **Lesson**: 教学型提示先问受众在不在：失败→在，成功→纯成本；只看照办率会被基线骗，须测无提示基线。
- **Refs**: `internal/tools/bash/hint.go`、`internal/tools/bash/advisory.go`、`eval/cases/bash-overreach/`、`docs/pitfalls/eval/explicit-bash-bans-in-prompts-…`
