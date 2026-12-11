### Plan artifact write needs context BEFORE Sink.Approved fires — added a separate ContextReceiver interface
- **Saw**: `planBridge.Approved(steps, batch)` lacks the `problem`/`why_now` (from propose) the plan artifact writer needs; widening it = third Sink break in one batch (after Phase C's `batch bool`, F1+F2's optionals).
- **Why**: every fake / recording sink implements Sink, each break drags unrelated tests in, calcifying into "don't change Sink"; a sibling optional interface costs one upcast.
- **Fix**: optional `propose.ContextReceiver { OnProposeStart(problem string, steps []string, whyNow string) }`, upcast by Execute before the picker pops (sibling of the other Refs optionals).
- **Lesson**: context for a subset of consumers → sibling-interface upcast (`if _, ok := sink.(ContextReceiver); ok`), not a parameter every caller takes.
- **Refs**: `internal/tools/propose/propose.go:Sink,DuplicateChecker,ProgressReporter,ContextReceiver,ArtifactReporter`, `cmd/seek/main.go:planBridge`（四个 optional 都实现）、docs/book/chapter-18.md
