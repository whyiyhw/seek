<!-- pitfalls-absorbed: original-section: tooling -->
### [已吸收] macOS sed is BSD: GNU regex extensions like `\?` silently match nothing
- **Saw**: a `sed -n 's/.*"code":\(-\?[0-9]*\).*/\1/p'` extraction in a bash test script returned EMPTY on macOS, while the same expression worked on Linux CI
- **Why**: BSD sed (what macOS ships, same Bash 3.2 world `web-gate.sh` already pins) does not support GNU's `\?` "zero or one" in basic regex — it parses as a literal-ish no-op that never matches; the substitution just never fires
- **Fix**: replace the sed with `grep -o '"code":-[0-9]*' | head -1 | cut -d: -f2` (`scripts/web-rename-manual.sh` `getcode()`); `grep -o` + `cut` is portable across both seds
- **Lesson**: extraction by pattern belongs to `grep -o`/`awk`, not `sed s///` with GNU-flavored regex — the failure mode is silent emptiness, which reads as "server returned nothing" and sends you debugging the wrong layer
- **Refs**: `scripts/web-gate.sh` header ("Bash 3.2 compatible … macOS ships 3.2")
- **已吸收**: 同根合并进 `macos-ships-bsd-userland-and-bash-3-2-three-linux-idioms-fail-silently.md`（2026-12-14 编纂性减法；本条为该根因下的一个症状，逐条细节保留在此） → `docs/pitfalls/tooling/macos-ships-bsd-userland-and-bash-3-2-three-linux-idioms-fail-silently.md`
