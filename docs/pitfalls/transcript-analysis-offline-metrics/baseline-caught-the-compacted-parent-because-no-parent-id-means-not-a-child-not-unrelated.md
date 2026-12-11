### compact 链的参照系把「被压缩掉的那个会话」也算进去了，重读率被稀释
- **Saw**: compact 链（c_5hh4uu）参照系=同 cwd 无 `parent_id` 会话的聚合重读率：fixture 25.00%、手工 50.00%（唯一无 fork 会话读 d.md 两遍）、真数据 70.25%（224 会话/4974 read）。
- **Why**: `parent.jsonl` 是父故无 `parent_id`，被算作未压缩，实为被压缩的历史；`无 parent_id` 只说明不是子，非与链无关。
- **Fix**: 参照系排除 `parent_id` 非空**且** `id ∈ 链的 parent_id 集合`的会话；fixture 25.00%→50.00%；口径入 `scripts/transcript-stats` 头注释与 `eval/fixtures/transcript-stats/README.md`，第四会话 `plain-no-fork` 为此设。
- **Lesson**: 对照组须「与实验组无关」；「无 X 标记」弱，会漏进同源样本；分母讲不清就数 fixture。
- **Refs**: `scripts/transcript-stats:analyse_chains`, `eval/fixtures/transcript-stats/compact-chain/`, `eval/README.md` `chains.baseline`
