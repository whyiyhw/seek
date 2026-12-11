### Default-depth `list_dir` answers nothing about a tree — and its output never said so (bash-overreach alternation)
- **Saw**: `bash-overreach` red-green ALTERNATING on identical binaries since 11-13 (4 PASS / 7 FAIL; FAILs `list_dir ≤ 1, bash ≥ 1`, PASSes `list_dir=1, bash=0`).
- **Why**: the prompt asks for a tree; `list_dir` defaults to `depth=1`, listing the 24 package dirs — no count, no size, no `depth` re-call pointer, so `bash find | wc` is the visible recovery. Not drift (descriptions byte-stable since `f99707f`).
- **Fix**: default-depth listings with subdirs now end `… N subdirectories not expanded at depth=1 — re-call with depth=2 (max 3) …`. 2026-11-18: hint read, 2/5 green on `11b2366`, all 5 `list_dir` FIRST → `max_bash_calls 0→1` + `max_bash_before_dedicated: 0`.
- **Lesson**: a `max_bash_calls=0` case answerable only with a NON-DEFAULT argument stays stochastic unless the default output names it; alternation across identical binaries is flakiness.
- **Refs**: `internal/tools/listdir/listdir.go`, `eval/cases/bash-overreach/README.md`, `eval/results/` 2026-11-13…18, card `c_lrilqc`
