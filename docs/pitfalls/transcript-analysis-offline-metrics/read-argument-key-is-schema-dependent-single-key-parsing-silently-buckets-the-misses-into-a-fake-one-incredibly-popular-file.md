### read-argument key is schema-dependent; single-key parsing silently buckets the misses into a fake "one incredibly popular file"
- **Saw**: an analyser reading only `"path"` and bucketing all parse failures into one file reported "file read 3800+ times" — near the 68% reread rate under test. Corpus 2026-11-19: `schema_version=2`/`=3` overwhelmingly use `"path"`; 2 calls use `"file"`; 1 puts the filename in `"offset"`; `"file_path"` never appears.
- **Why**: unparsed reads in one bucket inflate that bucket's identity; `grep file_path` hits output (`bash`/`edit` payloads) far more than arguments.
- **Fix**: `scripts/transcript-stats` resolves `path` > `file_path` > `file`; unresolvable reads go to one `unresolved` field, never a per-file bucket. `--read-key-mode path-only|naive-bucket` reproduces both shapes; `--selftest` asserts the three modes differ (50.0% vs 37.5% vs 62.5%).
- **Lesson**: an analyser's "can't parse" branch must be counted and named, never folded into the grouping key.
- **Refs**: `scripts/transcript-stats` (`read_path`), `eval/fixtures/transcript-stats/`, `eval/transcript-baseline/2026-11-19.md`
