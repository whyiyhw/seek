<!-- pitfalls-absorbed: original-section: ci-gates -->
### [已吸收] `gofmt -l` was red on windows-latest every night since the gate landed — `core.autocrlf` rewrites all `.go` files on checkout
- **Saw**: CI `test (windows-latest)` failed at its FIRST step `test -z "$(gofmt -l .)"` nightly from 2026-11-25 — same commit green on macOS/Ubuntu; it listed **all 742** tracked `.go` files.
- **Why**: the runner has `core.autocrlf=true`, so checkout turns every LF into CRLF while `gofmt` is byte-exact LF-only; `.gitattributes` pinned `*.sh` and the two `go:embed` globs, but Go sources never (`49747c7a`).
- **Fix**: `.gitattributes` gains `*.go text eol=lf`. Verify with `git -c core.autocrlf=true clone file://$PWD /tmp/probe && (cd /tmp/probe && gofmt -l . | wc -l)` → 742 before, 0 after. An already-CRLF checkout needs a fresh clone.
- **Lesson**: a cross-OS gate is only as portable as the bytes it reads — before a byte-exact check ask whether a Windows checkout can produce that byte stream; an all-files-in-red list is an environment shape, not a code defect.
- **Refs**: `.github/workflows/ci.yml`; siblings `tooling/core-autocrlf-editing-sh-on-windows-…`, `web-frontend-asset-plane/go-embed-serves-the-working-tree-bytes-…`
- **已吸收**: 同根合并进 `core-autocrlf-breaks-every-byte-exact-consumer-and-each-failure-looks-unrelated.md`（2026-12-14 编纂性减法；本条为该根因下的一个症状，逐条细节保留在此） → `docs/pitfalls/ci-gates/core-autocrlf-breaks-every-byte-exact-consumer-and-each-failure-looks-unrelated.md`
