### macOS ships BSD userland + bash 3.2 — three "works on Linux" idioms fail silently there
- **Saw** (three bugs, one root):
  1. **`mapfile`**: `.githooks/pre-commit` died `mapfile: command not found` on a fresh macOS clone, blocking every commit.
  2. **BSD sed**: `sed -n 's/.*"code":\(-\?[0-9]*\).*/\1/p'` returned EMPTY on macOS, same expression fine on Linux CI.
  3. **`mktemp -t name`**: `scripts/web-gate.sh` on ubuntu-latest failed `too few X's`; under `set -e` the whole gate went red before asserting anything.
- **Why**: Apple's `/bin/bash` is permanently 3.2 (post-3.2 is GPLv3) and `#!/usr/bin/env bash` resolves to it unless Homebrew bash is first in PATH — so `mapfile`/`readarray`, `${var^^}`, `declare -n` are all absent. BSD sed has no GNU `\?` in basic regex: it parses as a never-matching no-op, so the substitution never fires — silent emptiness that reads as "the server returned nothing". BSD `mktemp -t` treats its argument as a PREFIX while GNU treats it as a TEMPLATE requiring trailing X's.
- **Fix**: `read`-loop arrays instead of `mapfile` (`arr=(); while IFS= read -r l; do arr+=("$l"); done < <(...)`); extraction by `grep -o` / `awk`, not `sed s///` with GNU regex; `mktemp "${TMPDIR:-/tmp}/<name>.XXXXXX"`; POSIX classes (`[[:space:]]`) because mawk rejects `\s`.
- **Lesson**: for a script that ships to a team with Macs, the baseline is **bash 3.2 + BSD awk/sed/mktemp**, regardless of your own shell. All three modes are silent-or-misattributed (a blocked commit, an empty extraction, a red gate before any assertion), so a portability claim needs a run on the actual `/bin/bash`.
- **Refs**: `.githooks/pre-commit`, `scripts/web-rename-manual.sh:getcode`, `scripts/web-gate.sh:build_size`, `scripts/eval-trend.sh`, `scripts/install-serve.sh`
