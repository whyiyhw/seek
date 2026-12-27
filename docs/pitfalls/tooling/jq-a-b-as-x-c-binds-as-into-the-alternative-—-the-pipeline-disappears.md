### jq `a // b as $x | c` binds `as` INTO the `//` alternative — the pipeline disappears
- **Saw**: a `func_count` helper returned the whole `final_text` string instead of a number; minimal repro `jq '.final_text // "" as $txt | (["a"] | map($txt | contains(.)) | length)'` printed the text, while the `//`-without-`as` shape in `run.sh` extractors (`(.result // "" | contains("x"))`) behaved correctly — the trap is specific to `as`.
- **Why**: `as $var` extends its scope over the following pipeline, and that whole construct binds as the RIGHT OPERAND of `//`: `a // b as $x | c` parses as `a // (b as $x | c)`, not `(a // b) as $x | c`. The alternative evaluates truthy, so `a // <truthy>` short-circuits to `a`.
- **Fix**: parenthesise the alternative before `as`: `(.final_text // "") as $txt | (...)`. Grep the repo for `// .* as \$` to audit other occurrences.
- **Lesson**: when binding `as` after an expression containing `//` (or any operator looser than `|`), the parens are load-bearing — test the exact expression on the deployed jq, not a mental model of precedence.
- **Refs**: `eval/run.sh`, jq manual "Alternative operator" + "as"
