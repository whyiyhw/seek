#!/usr/bin/env bash
# Slim arm (2026-12-09 one-off, c_bf4q4x): full registry minus ask_user/propose (headless ModeDisabled) + references/schedule_wakeup (zero real calls). Needs SEEK_EVAL_PROVIDER/SEEK_EVAL_API_KEY exported; run from anywhere.
# Rows go to eval/ablation/slim/ (never eval/results/), tagged like ablate.sh rows.
set -u
wt=$(cd "$(dirname "$0")/../../.." && pwd)   # repo root
cd "$wt" || exit 2
passes=${PASSES:-3}
case_arg=${1:-}
tools="Skill,bash,edit,enter_worktree,exit_worktree,git,grep,list_dir,memory_amend,memory_archive,memory_observe,memory_recall,memory_remember,monitor,plan,read,skill_commit,skill_fetch,webfetch,write"
run_id=$(date -u +%Y%m%dT%H%M%SZ)-slim
mkdir -p eval/ablation/slim
for p in $(seq 1 "$passes"); do
  tmp=$(mktemp -d)
  if [ -n "$case_arg" ]; then sel=("$case_arg" ./seek); else sel=(--lane ablation '' ./seek); fi
  SEEK_EVAL_RESULTS_DIR="$tmp" SEEK_EVAL_EXTRA_ARGS="-tools $tools" \
    bash eval/run.sh "${sel[@]}"
  for f in "$tmp"/*.jsonl; do
    jq -c --arg r "$run_id" --argjson p "$p" '. + {ablate_run:$r, ablate_pass:$p, arm:"slim"}' "$f" \
      >> "eval/ablation/slim/$(basename "$f")"
  done
  rm -rf "$tmp"
done
echo "slim run_id=$run_id"
