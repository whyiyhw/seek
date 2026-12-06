### Grep tool with broad pattern can deadlock the agent — no recovery via /compact
- **Saw**: `grep "llm"` twice against a large codebase filled the context completely; `/compact` can't recover — its own call needs an LLM round-trip through the overflowed history.
- **Why**: `max_matches` (200) caps match count, not bytes — 20 matches × 7 context lines × variable line length hits 50 KiB/call; two calls ≈ 25K tokens fills the 128K window.
- **Fix**: two-layer cap in `internal/tools/grep/grep.go`: `maxOutputBytes = 16 KiB` on formatted output (back up to last newline, append "(truncated at N KiB; M KiB dropped — refine pattern)") and `maxLineChars = 240` per-line (rune-aware `…(truncated)` clip) — inside the tool, so the ceiling holds regardless of `max_matches`.
- **Lesson**: a per-tool budget is the worst case of one call, not the model's choice — a count cap doesn't bound bytes when payloads vary; every tool returning user content needs a hard byte ceiling plus a refine notice.
- **Refs**: `internal/tools/grep/grep.go:maxOutputBytes` + `truncateOutput`, `internal/tools/grep/grep_test.go:TestGrep_HardBytesCap`/`TestGrep_TruncatesLongLines`
