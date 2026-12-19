#!/usr/bin/env bash
# lane-auth-seed.sh — seed a runner's isolated SEEK_HOME with the active
# provider lane's credentials/config from run.sh's SANDBOX SEEK_HOME.
#
# Usage (sourced, NOT executed):
#   . "$SEEK_EVAL_REPO_ROOT/eval/tools/lane-auth-seed.sh"
#   lane_auth_seed "$home_dir"
#
# Why: eval/run.sh pins SEEK_HOME to its gitignored sandbox
# ($eval_root/tmp/seek-home by default) and exports the lane knobs
# (SEEK_EVAL_PROVIDER / SEEK_EVAL_PROVIDER_ARGS / *_API_KEY env). A
# runner.sh that overrides SEEK_HOME for its child invocation starts the
# child from an EMPTY home — the sandbox's config.json and stored browser
# login (opencode-auth.json) are invisible to seek, so the child dies at
# "no OpenCode credentials" / "no API key" on lanes that rely on
# config/login credentials even though the lane switch itself worked
# (2026-12-19 real-lane run: session-id-contract + print-deny-semantics
# + subagent-bg-resume + mcp-arm-runner + anchor-runner all red this way).
#
# Rules (README §Provider lane / §Isolation):
#   - source is the CALLER's $SEEK_HOME (run.sh's sandbox — an outer
#     sandbox redirecting the redirect), NEVER the real ~/.seek: the
#     token rule forbids eval tooling from reading ~/.seek/opencode-auth.json
#     (single-use refresh token; a side refresh invalidates seek's copy).
#   - copy $SEEK_HOME/config.json (if present) → $home_dir/config.json
#     (opendesign keys + any other lane preset the operator placed in
#     the sandbox config live there).
#   - on the opencode lane only (SEEK_EVAL_PROVIDER unset or opencode)
#     and only when no OPENCODE_API_KEY env key is set (an explicit key
#     always outranks the stored login inside seek, so no file needed):
#     copy $SEEK_HOME/opencode-auth.json → $home_dir/opencode-auth.json
#     with mode 0600 (same posture as internal/opencodeauth.Save).
#   - a missing source file is a quiet no-op (fake-key lanes have none).
#   - no SEEK_HOME at all → no-op.
#
# Never refreshes, never touches real ~/.seek. macOS bash 3.2 safe.
set -u

lane_auth_seed() {
  local home_dir=${1:?lane_auth_seed: home_dir required}
  local sandbox_home=${SEEK_HOME-}
  [ -n "$sandbox_home" ] || return 0
  mkdir -p "$home_dir" || return 1

  if [ -f "$sandbox_home/config.json" ]; then
    cp "$sandbox_home/config.json" "$home_dir/config.json" 2>/dev/null || true
  fi

  local lane=${SEEK_EVAL_PROVIDER:-opencode}
  if [ "$lane" = "opencode" ] && [ -z "${OPENCODE_API_KEY-}" ] \
     && [ -f "$sandbox_home/opencode-auth.json" ]; then
    cp "$sandbox_home/opencode-auth.json" "$home_dir/opencode-auth.json" \
      2>/dev/null || return 0
    chmod 600 "$home_dir/opencode-auth.json" 2>/dev/null || true
  fi
  return 0
}
