### git init names the branch from system config — Xcode CLT says main, CI says master
- **Saw**: the remote-guard e2e passed on a dev Mac but failed on all three CI OSes with `src refspec main does not match any`.
- **Why**: on that Mac, `init.defaultBranch=main` comes from Xcode CLT's system gitconfig (`/Library/Developer/CommandLineTools/usr/share/git-core/gitconfig`), so a temp `HOME` doesn't remove it. CI runners have no such setting, so `git init` creates `master`.
- **Fix**: the fixture runs `git symbolic-ref HEAD refs/heads/main` after `init` (`-b` needs git 2.28+) and sets `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null`.
- **Lesson**: pin every git name a test asserts on. Check with `git config --show-origin`.
- **Refs**: `cmd/seek/autopilot_lane_e2e_test.go:autopilotGitRepo`
