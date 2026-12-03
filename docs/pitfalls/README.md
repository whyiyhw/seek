# seek pitfalls log

Things that surprised us, and what we learned. **Single source of truth** — when
something non-obvious bites, write it here. Since 2026-11-20 (card c_uxznyn) the
ledger is **one entry per file** under this directory: `<section>/<slug>.md` for
live entries, `absorbed/` for superseded ones. The old single file
[`docs/pitfalls.md`](../pitfalls.md) is a static pointer stub — the split ended the
pattern where every branch appending to one file met every other branch in a merge
conflict (31 of 46 conflict events in one week, 2026-11).

## Format

```markdown
### Short symptom title
- **Saw**: what was observed (visible behaviour, not internal cause)
- **Why**: root cause in one or two sentences
- **Fix**: what we changed; commit hash
- **Lesson**: the takeaway for future-us
- **Refs**: optional — file paths, external docs, related entries
```

Keep entries **terse**: if you're writing a paragraph, the lesson is hiding in it.
The file starts with the `### ` heading — no frontmatter, no metadata line.

## Policy

- AI assistants: on every non-obvious fix or surprising constraint, **create one
  file under `docs/pitfalls/<section>/`** AND add a `Pitfall:` trailer to the commit
  ([`AGENTS.md`](../../AGENTS.md)). Humans: same; `scripts/extract-pitfalls.sh`
  sanity-checks that recent trailers line up with entries here.
- **Counts are computed, never stored**: `bash scripts/pitfalls-count.sh` prints
  live/absorbed totals, per-section distribution and the rollup from this directory;
  `--check` validates entry format (heading + Saw/Why/Fix/Lesson bullets, legal
  directory names, no duplicate slugs). No `--write`, no generated block.
- **Sections = directories**, the kebab-case form of the old `## ` name (`Hook / memory`
  → `hook-memory/`). Reuse an existing one when the category fits; one prefix, one
  directory — don't spawn `tui-2/`.
- **Slugs** come from the title (lowercase, non-`[a-z0-9]`/CJK folded to `-`); CJK is
  kept so Chinese titles stay greppable. A collision gets a `-2` suffix.
- Appends only. Editing an old entry is fine when it fixes a fact; moving it to
  `absorbed/` is an archive pass's job, not a feature branch's.

## Finding entries

Most citations predate the split and say `docs/pitfalls.md "entry title"`. Resolve by
title: `grep -rl '<entry title>' docs/pitfalls/`.

## Live vs absorbed (marking rule)

- `### [已吸收]` at the start of a heading marks an entry whose *subject* was
  superseded or removed (subsystem deleted, design reversed, model/dependency gone).
  Following it today would steer you wrong.
- Every absorbed entry carries a trailing `- **已吸收**: reason → pointer` bullet and
  lives in [`absorbed/`](absorbed/), starting with one metadata line
  (`<!-- pitfalls-absorbed: original-section: … -->`); the body below it is verbatim.
- A pitfall whose fix landed but whose constraint still holds is **not** absorbed —
  that is the normal shape of a live pitfall. Only design-level supersession marks.
- **Live pitfall = any `### ` heading without the `[已吸收]` prefix, outside
  `absorbed/`.** `scripts/pitfall-to-eval.sh` scaffolds only from live entries.
- **Archive pass**: marked entries stay in their section until a periodic pass moves
  them verbatim into `absorbed/`. History: the 2026-11-19 pass created
  `docs/pitfalls-archive.md` (15 entries, 26 031 B); the 2026-11-20 split folded that
  file into `absorbed/` (`git log -- docs/pitfalls-archive.md` keeps the pass header).
- `Reading order for newcomers` below is prose navigation, not entries — not counted.

## Reading order for newcomers

1. `deepseek-api/` — the optimisation surface that justifies the project
2. `tui/` — most of the user-visible polish
3. `go/`, `tooling/` as needed when you trip on them

## Tool-failure self-recovery

Doctrine: self-recovery first — "ask the user" is the LAST resort. (Moved out of
AGENTS.md 2026-11-14 under a budget ratchet; AGENTS.md keeps the core + a pointer.)

- **Read the error.** Results carry category-specific hints — webfetch prefixes
  (`[webfetch: blocked target]`), bash `Hint:` clauses, permission denials naming
  alternatives. The answer is usually IN the error.
- **Try alternative paths.** webfetch garbage on an HTML page? Try raw GitHub, the
  API reference, a mirror, the project's own `docs/`. bash denied in plan-analyze?
  Use the purpose-built tool (`git` not `bash("git log")`, `webfetch` not `curl`).
- **Check local context first.** `list_dir docs/` + `grep` before asking the user to
  paste anything — the CWD often answers it; the repo is closer than the internet.
- **Re-frame to source.** "I can't fetch the docs to answer Y" usually becomes
  "I can answer Y from the code" — for behaviour, the source beats the docs.
- **Actually blocked? Ask SPECIFIC questions** via `ask_user` with a 2–4 option picker,
  not free-form. Shifting lookup work to the user inverts seek's value proposition.

## Split mechanics (for maintainers)

`scripts/pitfalls-split.sh` did the one-time conversion and stays re-runnable on
purpose: a branch still carrying old-format entries runs it once after merging main,
and the entries become normal files (already-migrated ones are skipped byte-identically).
The stub in `docs/pitfalls.md` says the same.
