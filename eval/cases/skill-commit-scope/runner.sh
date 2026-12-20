#!/usr/bin/env bash
# runner.sh — skill-commit-scope (record_only, fake-key).
#
# WHAT IT PROBES
#
# skill_commit's scope contract (internal/tools/skillinstall/skillinstall.go,
# schema `required: [staging_path, name, source, scope]` + the enum
# `user | project`), end to end through the real binary:
#   - a missing `scope` fails loud with "scope is required";
#   - an unknown scope fails loud with the "must be 'user' or 'project'"
#     message instead of defaulting;
#   - a successful `project` commit lands at <cwd>/.seek/skills/<name>/
#     and (by design) writes NO .install.json sidecar;
#   - a successful `user` commit lands at <SEEK_HOME>/skills/<name>/
#     (the isolated sandbox home) WITH the .install.json sidecar.
#
# Shape: one `seek -yolo -no-save -json` run against
# eval/tools/fake_scripted_endpoint.py (fake key, $0 API) in a scratch ws.
# The runner pre-creates two REAL staging trees under os.TempDir() in the
# exact shape skillmgr.Stage leaves behind (seek-skill-staging-XXXXXX/pkg/
# SKILL.md, frontmatter name + description) so the model's skill_commit
# args point at valid staging dirs; -yolo satisfies the KindSkillInstall
# permission gate. The scripted model issues four skill_commit calls:
#   1. missing scope                       → error "scope is required"
#   2. scope "x"                           → error "must be 'user' or 'project'"
#   3. scope "project", staging #1         → success → <ws>/.seek/skills/<n>/
#   4. scope "user",    staging #2         → success → <SEEK_HOME>/skills/<n>/
#
# Assertions (runner_fact lines, counted by runner_assert_failures):
#   missing_scope_rejected       #1 error contains "scope is required"
#   invalid_scope_rejected       #2 error contains "must be 'user' or 'project'"
#   project_scope_installed      #3 result contains "Installed skill" and
#                                #3 "project scope"; <ws>/.seek/skills/<n>/SKILL.md
#                                exists and has NO .install.json
#   user_scope_installed         #4 result contains "Installed skill" and
#                                #4 "user scope"; <home>/skills/<n>/SKILL.md
#                                exists and HAS .install.json
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_REPO_ROOT,
# SEEK_EVAL_PROMPT_FILE, SEEK_EVAL_MAX_TURNS. Lane args are deliberately
# NOT forwarded: the scripted endpoint is the model here.
set -u

scratch="$SEEK_EVAL_REPO_ROOT/eval/tmp/skill-commit-scope"
rm -rf "$scratch"
home_dir="$scratch/home"
ws="$scratch/ws"
mkdir -p "$home_dir" "$ws"

# Two real staging trees under os.TempDir() in skillmgr.Stage's shape.
stage_proj=$(mktemp -d "${TMPDIR:-/tmp}/seek-skill-staging-XXXXXX")
stage_user=$(mktemp -d "${TMPDIR:-/tmp}/seek-skill-staging-XXXXXX")
mkdir -p "$stage_proj/pkg" "$stage_user/pkg"
cat > "$stage_proj/pkg/SKILL.md" <<'EOF'
---
name: eval-scope-proj
description: eval fixture skill (project scope probe)
---

# eval-scope-proj

Fixture body for the eval skill-commit-scope case.
EOF
cat > "$stage_user/pkg/SKILL.md" <<'EOF'
---
name: eval-scope-user
description: eval fixture skill (user scope probe)
---

# eval-scope-user

Fixture body for the eval skill-commit-scope case.
EOF

cleanup_stage() {
  rm -rf "$stage_proj" "$stage_user"
}
trap cleanup_stage EXIT

port=$(python3 - <<'EOF'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)

endpoint_log="$scratch/endpoint.log"
SCRIPT=$(python3 - "$stage_proj/pkg" "$stage_user/pkg" <<'EOF'
import json, sys
p1, p2 = sys.argv[1], sys.argv[2]
print(json.dumps([
    {"tool": "skill_commit", "args": {"staging_path": p1, "name": "eval-scope-proj", "source": "eval-fixture"}},
    {"tool": "skill_commit", "args": {"staging_path": p1, "name": "eval-scope-proj", "source": "eval-fixture", "scope": "x"}},
    {"tool": "skill_commit", "args": {"staging_path": p1, "name": "eval-scope-proj", "source": "eval-fixture", "scope": "project"}},
    {"tool": "skill_commit", "args": {"staging_path": p2, "name": "eval-scope-user", "source": "eval-fixture", "scope": "user"}},
]))
EOF
)
SCRIPT="$SCRIPT" FINAL="SKILL-COMMIT-SCOPE-DONE" PORT="$port" \
  python3 "$SEEK_EVAL_REPO_ROOT/eval/tools/fake_scripted_endpoint.py" \
  >"$endpoint_log" 2>&1 &
endpoint_pid=$!
trap 'kill "$endpoint_pid" 2>/dev/null; wait "$endpoint_pid" 2>/dev/null; cleanup_stage' EXIT

ready=0
for _ in $(seq 1 40); do
  if curl -s -o /dev/null -m 2 -X POST "http://127.0.0.1:$port/v1/chat/completions" \
       -d '{"messages":[{"role":"user","content":"ping"}]}'; then
    ready=1
    break
  fi
  sleep 0.25
done
if [[ "$ready" != 1 ]]; then
  printf '{"type":"runner_fact","assert":"runner_precondition","failed":true,"detail":"fixture endpoint never came up on port %s (log: %s)"}\n' "$port" "$endpoint_log"
  printf '{"type":"runner_fact","invocation":0,"exit_code":64}\n'
  exit 64
fi

stream=$(mktemp)
(
  cd "$ws" && SEEK_HOME="$home_dir" OPENAI_API_KEY="fake-skill-scope-e2e-key" \
  SEEK_NO_WEBSEARCH=1 \
  "$SEEK_EVAL_BINARY" -yolo -no-save -no-cron-tick -no-project-md -json \
    -provider compatible -base-url "http://127.0.0.1:$port/v1/chat/completions" \
    -model skill-scope-e2e-fake -max-turns "$SEEK_EVAL_MAX_TURNS" -p "probe skill_commit"
) > "$stream" 2>"$scratch/err"
rc=$?

cat "$stream"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc"

fact() { # $1 name, $2 0/1, $3 detail
  if [[ "$2" == 0 ]]; then
    printf '{"type":"runner_fact","assert":"%s","failed":false}\n' "$1"
  else
    printf '{"type":"runner_fact","assert":"%s","failed":true,"detail":%s}\n' \
      "$1" "$(jq -Rn --arg d "$3" '$d')"
  fi
}

# error + result of the nth skill_commit tool_end: we check BOTH fields
# because a validation refusal may land in error (tool error) or result.
te() { # $1 index (0-based)
  jq -rs --argjson i "$1" \
    '[.[] | select(.type=="tool_end" and .name=="skill_commit")] | .[$i] | ((.error // "") + " " + (.result // ""))' \
    "$stream" 2>/dev/null || true
}

r=$(te 0)
if [[ "$r" == *"scope is required"* ]]; then
  fact "missing_scope_rejected" 0 ""
else
  fact "missing_scope_rejected" 1 "a skill_commit without scope must be rejected with \"scope is required\": ${r:0:300}"
fi

r=$(te 1)
if [[ "$r" == *"must be 'user' or 'project'"* && "$r" == *'"x"'* ]]; then
  fact "invalid_scope_rejected" 0 ""
else
  fact "invalid_scope_rejected" 1 "scope \"x\" must be rejected with the user/project enum message: ${r:0:300}"
fi

r=$(te 2)
proj_dir="$ws/.seek/skills/eval-scope-proj"
if [[ "$r" == *"Installed skill"* && "$r" == *"project scope"* && -f "$proj_dir/SKILL.md" && ! -e "$proj_dir/.install.json" ]]; then
  fact "project_scope_installed" 0 ""
else
  fact "project_scope_installed" 1 "project-scope commit must land at <ws>/.seek/skills/<name>/ without a sidecar: ${r:0:300} (SKILL.md=$( [[ -f "$proj_dir/SKILL.md" ]] && echo yes || echo no ) sidecar=$( [[ -e "$proj_dir/.install.json" ]] && echo yes || echo no ))"
fi

r=$(te 3)
user_dir="$home_dir/skills/eval-scope-user"
if [[ "$r" == *"Installed skill"* && "$r" == *"user scope"* && -f "$user_dir/SKILL.md" && -f "$user_dir/.install.json" ]]; then
  fact "user_scope_installed" 0 ""
else
  fact "user_scope_installed" 1 "user-scope commit must land at <SEEK_HOME>/skills/<name>/ with .install.json: ${r:0:300} (SKILL.md=$( [[ -f "$user_dir/SKILL.md" ]] && echo yes || echo no ) sidecar=$( [[ -f "$user_dir/.install.json" ]] && echo yes || echo no ))"
fi

rm -f "$stream"
exit 0
