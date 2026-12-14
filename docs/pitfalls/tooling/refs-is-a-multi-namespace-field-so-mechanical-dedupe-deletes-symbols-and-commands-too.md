### Refs 行是逐 token 语义的——机械去重会连同名字的非路径引用一起删掉
- **Saw**: 台账瘦身时写脚本「删除 Refs 里已在正文出现过的 backtick token」，90 个文件省 1956B，但产出 `- **Refs**: §8, \`docs/prd/…\`, commit .` / `internal/acp/server.go (frame routing + )` 这类破损行——`z.array`、`git show v0.12.1`、`navigate`、`§2 注释` 都被当成路径 token 删了。
- **Why**: 同名字符串在 Refs 里可能指**代码符号**（`navigate` 是函数名、`z.array` 是类型）、**命令**（`git show v0.12.1`）、**文档节**（`§8`），不都指路径。「正文已出现过」这个判据只证明重复，不证明该留哪一个。
- **Fix**: 全量 `git checkout -- docs/pitfalls` 回滚，改用手选合并（11 条同根 → 3 条），Refs 逐条人工写。判据回到「不丢锚点优先于省字节」。
- **Lesson**: 文档字段里混着多种引用命名空间时，正则去重是有损操作——它能省 2KB，代价是引用面静默失效且校验脚本查不出（`pitfalls-count --check` 只查字段存在，不查字段内容可解析）。
- **Refs**: 本次 2026-12-14 同根合并提交；`scripts/pitfalls-count.sh --check`
