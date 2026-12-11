### Zero hits for the old-path grep does not mean links survived a move — relative spellings lack the prefix
- **Saw**: 4 PRDs `git mv`'d into `docs/prd/archive/` (31850170); `git grep` for the old full paths was empty, yet two links still didn't resolve — one kept the relative spelling `./prd/<file>.md`, another was one `../` short all along with only its filename rewritten.
- **Why**: rewrite and acceptance shared one full-path string; relative spellings never contain that prefix, so neither replace nor grep reach them — a check sharing the bug's blind spot is green either way.
- **Fix**: accept by resolution — resolve every relative `.md`/`.html` target and diff against the pre-move tree; repointed both (`docs/guide-memory.md`, `eval/cases/serve-web-stream/README.md`, c_cq77nj).
- **Lesson**: after a move, acceptance is "every link resolves", not "the old string is gone"; when quoting a broken target in an entry, use a placeholder or the entry becomes an old-path hit.
- **Refs**: `docs/prd/archive/README.md`; card c_cq77nj
