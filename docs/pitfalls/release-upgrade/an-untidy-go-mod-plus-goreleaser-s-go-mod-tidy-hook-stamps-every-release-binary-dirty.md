### An untidy go.mod plus goreleaser's `go mod tidy` hook stamps every release binary +dirty
- **Saw**: the v0.15.0 (and v0.14.0) release binaries print `v0.15.0+dirty · b6dbbc6+`, even though they were built by CI from a clean tag checkout.
- **Why**: `.goreleaser.yml` runs `go mod tidy` as a before-hook. go.mod was not tidy, so the hook rewrote go.mod/go.sum on the runner, and the Go toolchain stamps `+dirty` whenever the tree is modified at build time.
- **Fix**: commit a tidy go.mod, and CI runs `go mod tidy -diff` (ubuntu job only: a CRLF checkout on Windows could false-positive).
- **Lesson**: a build hook that writes into the tree turns any drift into a dirty stamp; gate the drift before the tag, not after.
- **Refs**: `.goreleaser.yml` `before.hooks`, `.github/workflows/ci.yml` cross-build, `internal/upgrade/version.go` (semver compare ignores `+build`).
