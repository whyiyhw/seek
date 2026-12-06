### GoReleaser owns the GitHub release — `gh release create` collides on tag push
- **Saw**: a release card prescribing "`gh release create` (body = the tag message)" fails with `release already exists`; the reverse order leaves a lightweight tag at the default-branch head that the annotated tag push can't replace.
- **Why**: `.github/workflows/release.yml` triggers on every `v*` tag push and runs GoReleaser, whose `release:` block publishes a non-draft release (archives + auto changelog) in seconds — the object exists before anyone can create it.
- **Fix**: (1) push the annotated tag alone, message = the release note; (2) wait for the `release` workflow to upload the archives; (3) `gh release edit vX.Y.Z --notes-file docs/release-notes-vX.Y.Z.tagmsg`. `gh release create` is correct only if the workflow never ran and the annotated tag is already pushed.
- **Lesson**: when a workflow publishes the release, the body is an **edit**, not a **create**; its one source stays the `.tagmsg` file (also the annotated tag object) — v0.12.3's release body equals its tag message for this reason.
- **Refs**: `.goreleaser.yml` (`release:` block), `docs/budget.json` CHANGELOG.md entry
