# seek pitfalls log

Things that surprised us, and what we learned — **single source of truth**. Since
2026-11-20 (card c_uxznyn) the ledger is **one entry per file**: `<section>/<slug>.md`
for live entries, `absorbed/` for superseded ones. The old single file
[`docs/pitfalls.md`](../pitfalls.md) is a static pointer stub — the split ended the
pattern of every branch appending to one file and colliding in a merge conflict
(31 of 46 conflict events in one week, 2026-11).

## Format

```markdown
### Short symptom title
- **Saw**: what was observed (visible behaviour, not internal cause)
- **Why**: root cause in one or two sentences
- **Fix**: what we changed; commit hash
- **Lesson**: the takeaway for future-us
- **Refs**: optional — file paths, external docs, related entries
```

Keep entries **terse**: a paragraph usually hides the lesson. The file starts with the
`### ` heading — no frontmatter, no metadata line.

## Policy

- AI assistants: on every non-obvious fix or surprising constraint, **create one
  file under `docs/pitfalls/<section>/`** AND add a `Pitfall:` trailer to the commit
  ([`AGENTS.md`](../../AGENTS.md)). Humans: same; `scripts/extract-pitfalls.sh`
  sanity-checks that recent trailers line up.
- **Counts are computed, never stored**: `bash scripts/pitfalls-count.sh` prints
  live/absorbed totals, per-section distribution and the rollup; `--check` validates
  entry format (heading + Saw/Why/Fix/Lesson bullets, legal directory names, no
  duplicate slugs). No `--write`, no generated block.
- **Sections = directories**, the kebab-case form of the old `## ` name (`Hook / memory`
  → `hook-memory/`). Reuse an existing one when it fits; one prefix, one directory —
  don't spawn `tui-2/`.
- **Slugs** come from the title (lowercase, non-`[a-z0-9]`/CJK folded to `-`); CJK is
  kept so Chinese titles stay greppable. A collision gets a `-2` suffix.
- **One entry per file, enforced**: `--check` ⑧ rejects a file carrying more than one
  `### ` heading, because the count, the Refs bound and `grep -rl '<title>'` all assume
  one entry per path. Two files shipped with two entries each until 2026-12-14; they
  were split then, not grandfathered.
- **The `Refs` line is not bytes**: it is a LOCATOR (path / symbol / command / doc
  section) and the ledger's index, so `scripts/weight.sh` does not weigh it (same
  reasoning as `absorbed/`: what is not prose is not weighed). The exemption is bounded
  by `--check` ⑦ — a Refs line over **500B or 12 backtick tokens** is red (measured max
  in-tree: 424B / 11). Prose that wants room belongs in `Why` / `Lesson`, where the
  budget can see it. `c_2s6plb`, user decision 2026-12-14.
- Appends only. Editing an old entry is fine when it fixes a fact; moving it to
  `absorbed/` is an archive pass's job, not a feature branch's.

## Finding entries

Most citations predate the split and say `docs/pitfalls.md "entry title"`; resolve by
title: `grep -rl '<entry title>' docs/pitfalls/`.

## Live vs absorbed (marking rule)

- `### [已吸收]` at the start of a heading marks an entry whose *subject* was
  superseded or removed (subsystem deleted, design reversed, model/dependency gone);
  following it today would steer you wrong.
- Every absorbed entry carries a trailing `- **已吸收**: reason → pointer` bullet and
  lives in [`absorbed/`](absorbed/), starting with one metadata line
  (`<!-- pitfalls-absorbed: original-section: … -->`); the body below it is verbatim.
- A pitfall whose fix landed but whose constraint holds is **not** absorbed — that is
  the normal shape of a live pitfall; only design-level supersession marks.
- **Live pitfall = any `### ` heading without the `[已吸收]` prefix, outside
  `absorbed/`.** `scripts/pitfall-to-eval.sh` scaffolds only from live entries.
- **Same-root consolidation** (first pass 2026-12-14, 11 entries → 3): when N entries
  share ONE root cause and each records a different symptom of it, write one entry that
  lists the symptoms and the single mechanism, and move the originals to `absorbed/`
  with a `- **已吸收**: 同根合并进 …` pointer. This is a **weighing** move, not a
  judgement about which entries are "worse": nothing in the ledger may lose a distinct
  *mechanism*, only a restatement of one. Heuristics used for that pass, reusable —
  (a) several entries whose `Why` is the same environment property (a checkout mode, a
  BSD-vs-GNU userland, a driver that judges its own output); (b) an entry that only
  restates another entry's `Why` with a different symptom; (c) same section + same
  subsystem + the newest is a superset. Run it when headroom drops below ~1% (that
  pass ran at 17 B, i.e. effectively zero); under the Refs exemption the signal is the
  *prose* headroom, not the raw file bytes. If two survivors still disagree about the
  mechanism, they are not a family — stop.
- **Archive pass**: marked entries stay in their section until a periodic pass moves
  them verbatim into `absorbed/` (2026-11-19 created `docs/pitfalls-archive.md` — 15
  entries, 26 031 B — and 2026-11-20 folded it into `absorbed/`; `git log -- docs/pitfalls-archive.md` keeps the pass header).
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
  alternatives.
- **Try alternative paths.** webfetch garbage on an HTML page? Try raw GitHub, the
  API reference, a mirror, the project's own `docs/`. bash denied in plan-analyze?
  Use the purpose-built tool (`git` not `bash("git log")`, `webfetch` not `curl`).
- **Check local context first.** `list_dir docs/` + `grep` before asking for a paste —
  the CWD often answers it; the repo is closer than the internet.
- **Re-frame to source.** "I can't fetch the docs to answer Y" → "I can answer Y from
  the code": for behaviour, the source beats the docs.
- **Actually blocked? Ask SPECIFIC questions** via `ask_user` with a 2–4 option picker,
  not free-form — shifting lookup work to the user inverts seek's value.

## Split mechanics (for maintainers)

`scripts/pitfalls-split.sh` did the one-time conversion and stays re-runnable: a branch
still carrying old-format entries runs it once after merging main, and the entries
become normal files (already-migrated ones are skipped byte-identically).
