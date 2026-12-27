### A macOS job that gets no runner turns the run red
- **Saw**: `test (macos-latest)` red after exactly 15 min, no log.
- **Why**: GitHub had no machine: job `cancelled` with 0 steps, run `failure`.
- **Fix**: `retry-lost-runner.yml` restarts it.
- **Lesson**: zero steps = never ran.
- **Refs**: run 52087629128
