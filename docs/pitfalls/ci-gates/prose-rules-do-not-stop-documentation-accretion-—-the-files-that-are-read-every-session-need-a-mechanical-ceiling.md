### Prose rules do not stop documentation accretion — the files that are read every session need a mechanical ceiling
- **Saw**: `AGENTS.md` (3178 words) and `CLAUDE.md` (3054) are ~2x dsh's root file (gate-capped at 1600), and both grew in the change that measured them — every addition individually justified.
- **Why**: read every session, every word is paid in prompt tokens forever while the cost is invisible at writing time; dsh's accretion happened with the rule and reviewer attention already in place.
- **Fix**: `scripts/verify-doc-budgets.sh` + `scripts/doc-budgets.tsv`, wired as a CI job — both FROZEN at current size with an 1800-word target (additions require displacement); reference docs, PRDs and `pitfalls.md` unbudgeted; a missing budgeted file also fails, so a rename can't orphan its budget; Bash 3.2 compatible (no `mapfile`, no associative arrays).
- **Lesson**: word count forces the relocation decision when content is added — the only moment the author can place it correctly; apply to per-session-cost files, never files whose length is their value.
- **Refs**: `.github/workflows/ci.yml`, dsh `.agents/notes/implemented/process/2026-07-04-doc-tiers-and-budgets.md`
