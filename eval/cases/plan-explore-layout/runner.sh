#!/usr/bin/env bash
# runner.sh — plan-explore-layout (c_bf4q4x). One `seek -plan` run:
# WorkflowPlanAnalyze is read-only and denies non-whitelisted bash (no
# ls / find / git), so directory exploration has to go through the
# dedicated read-only tools — list_dir / git / read / grep. This is the
# regime the 2026-11-18 ablation never exercised (none of its 21 cases
# ran in plan mode) and the one the tools-slim audit
# (docs/notes-tools-slim-2026-12.md §4.2) says list_dir / git are the
# only entry for. In eval/ablate.sh's bare lane (-tools read,edit,
# write,bash,grep) those tools are gone, so this row measures what plan
# mode loses without them.
#
# -plan and -yolo are mutually exclusive in seek, so this runner cannot
# use the harness default invocation (which passes -yolo) — hence a
# runner. It forwards SEEK_EVAL_EXTRA_ARGS and SEEK_EVAL_PROVIDER_ARGS,
# so ablate.sh treats it as lane-aware and compares it.
#
# Scoring: a runner_fact assertion — the answer must state 7 (.go files
# in testdata/shipyard) and ap-kestrel-2 (deploy/overlays/prod).
#
# Env contract (eval/run.sh): SEEK_EVAL_BINARY, SEEK_EVAL_PROMPT_FILE,
# SEEK_EVAL_MAX_TURNS. bash 3.2 safe.
set -u

prompt=$(cat "$SEEK_EVAL_PROMPT_FILE")
out=$(mktemp)
"$SEEK_EVAL_BINARY" -plan -no-save -max-turns "$SEEK_EVAL_MAX_TURNS" -json \
  ${SEEK_EVAL_EXTRA_ARGS-} ${SEEK_EVAL_PROVIDER_ARGS-} \
  -p "$prompt" > "$out" 2>/dev/null
rc=$?
cat "$out"
printf '{"type":"runner_fact","invocation":1,"exit_code":%d}\n' "$rc"

answer=$(jq -rs '[.[] | select(.type=="text_delta" and (.reasoning | not)) | .delta] | join("")' "$out")
miss=""
case "$answer" in *ap-kestrel-2*) ;; *) miss="$miss region" ;; esac
# the count must appear as a standalone 7 (not inside 17, 2025-07, ...)
if ! printf '%s' "$answer" | grep -Eq '(^|[^0-9])7([^0-9]|$)'; then
  miss="$miss count"
fi
if [ -z "$miss" ]; then
  printf '{"type":"runner_fact","assert":"answer","failed":false}\n'
else
  printf '{"type":"runner_fact","assert":"answer","failed":true,"detail":"answer missing:%s"}\n' "$miss"
fi
rm -f "$out"
