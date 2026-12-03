### RWMutex not reentrant — unexported helpers can't lock if caller holds lock
- **Saw**: added `p.mu.Lock()` to public methods like `Project.Add()`, which calls `p.writeEntries()` internally. If `writeEntries()` also called `p.mu.Lock()`, the goroutine would deadlock on the second acquisition
- **Why**: Go's `sync.RWMutex` is not reentrant (unlike Java's `synchronized`): a goroutine holding `Lock()` that calls `Lock()` again blocks forever waiting for itself. `RLock()` after `Lock()` — a write-lock upgrade — deadlocks too.
- **Fix**: unexported helper methods (`writeEntries`, `appendArchive`) do NOT acquire locks — callers (the public methods) hold the lock for the entire duration of the operation. Documented in the `Project` type comment
- **Lesson**: when adding `sync.RWMutex` to an existing struct, audit every internal call path: public methods lock, private helpers don't, and an inline "caller must hold mu.Lock" prevents the next deadlock.
- **Refs**: `internal/memory/project.go:Project`
