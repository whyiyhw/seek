### "Respond with JSON only" instructions to the reasoner are unreliable
- **Saw**: `/distill` and `seek -dream` both ask the reasoner for a strict JSON array via system prompt. The reasoner still produces ` ```json\n[...]\n``` ` fences, "Here are the candidates:" prose preambles, or a single `{...}` object when there's exactly one candidate.
- **Why**: chain-of-thought training pulls the model toward "explain itself" output. The system prompt is a strong nudge, not a hard constraint — and `deepseek-reasoner` has no JSON-mode flag (it doesn't accept the standard `response_format` parameter most chat models take)
- **Fix**: every reasoner-output parser ships with three tolerances: strip the leading ` ``` ` / ` ```json ` fence + trailing ` ``` `; trim leading prose up to the first `[`/`{`; accept single objects as 1-element arrays — see `internal/memory/distill.go:ParseCandidates` and `dream.go:ParseLCandidates`
- **Lesson**: never rely on a "respond with JSON only" instruction alone, especially for reasoner-class models. Build the tolerant parser the moment you wire the first reasoner call; the fence wrap and prose preamble WILL show up
- **Refs**: `internal/memory/dream.go`
