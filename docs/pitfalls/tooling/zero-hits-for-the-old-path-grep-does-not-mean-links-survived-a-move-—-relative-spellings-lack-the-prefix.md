### zero hits for the old-path grep does not mean links survived a move — relative spellings lack the prefix
- **Saw**: 4 PRDs `git mv`'d into `docs/prd/archive/` (31850170); `git grep` for the old full paths was empty, yet two targets didn't resolve: one kept `./prd/<moved-file>.md`, another was one `../` short (`../../docs/prd/<moved-file>.md`).
- **Why**: rewrite and acceptance shared one full-path string; relative spellings never contain that prefix — a check sharing the bug's blind spot is green either way.
- **Fix**: accept by resolution — resolve every relative `.md`/`.html` target to an existing path, diff against the pre-move tree (13 unrelated older pairs; `ci.yml` has no link gate); repointed in `docs/guide-memory.md` 与 `eval/cases/serve-web-stream/README.md` (c_cq77nj).
- **Lesson**: after a move, acceptance is "every link resolves", not "the old string is gone"; `git grep` stays a coarse pre-filter. Quote a broken target with a placeholder, or the entry itself becomes an old-path hit.
- **Refs**: `docs/prd/archive/README.md` policy (inbound → `archive/<file>.md`); card c_cq77nj
