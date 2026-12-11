### A read that reached EOF but got elided still vouched for the whole file
- **Saw**: I3 (full-read vouches) + I4 (cap+elide) co-landed; Observe checked only `reachedEOF && offset<=1 && !truncated` (scan terms, not what the model RECEIVED): a 70 KiB file of sub-1-KiB lines hit EOF untruncated but over the 64 KiB cap → middle elided, Observe still fired, authorising overwrite of ~38 KiB unseen; ditto in-band elision (over-long line → 1 KiB + marker).
- **Why**: scan property ("covered the file") ≠ result property ("seen every byte"); elision splits them, untested on both sides.
- **Fix**: `read` tracks both elision kinds: full-but-elided → `NoteElided`, not `Observe`; `StatusElided` refusal names the real recovery (`edit` / ask the user), NOT "read it again" (same parts re-elide); stale outranks elided.
- **Lesson**: test co-landing features' INTERSECTION; recovery advice must be achievable — the model retries the impossible.
- **Refs**: `internal/tools/read/read.go`, `internal/fsobserve/fsobserve.go:StatusElided`, `internal/tools/read/read_improved_test.go:TestRead_ResultElidedFullReadDoesNotVouch`
