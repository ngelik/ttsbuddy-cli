#!/usr/bin/env bash
# Never infer live acceptance from a green push build or a skipped dispatch.
set -euo pipefail

[[ "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ && "$GITHUB_REPOSITORY" == ngelik/ttsbuddy-cli ]]
runs=$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/ci.yml/runs?event=workflow_dispatch&branch=main&head_sha=$GITHUB_SHA&per_page=100")
run=$(jq -er --arg sha "$GITHUB_SHA" '
    [.workflow_runs[] | select(.head_sha == $sha and .event == "workflow_dispatch"
        and .head_branch == "main" and .actor.login == "ngelik"
        and .head_repository.full_name == "ngelik/ttsbuddy-cli")]
    | max_by(.id)
    | select(.conclusion == "success" and (.created_at | fromdateiso8601) >= (now - 14400))
    | .id | numbers' <<< "$runs") || {
    echo "No recent successful pre-tag dispatch on the tagged commit." >&2
    exit 1
}
gh api "repos/$GITHUB_REPOSITORY/actions/runs/$run/jobs" |
    jq -e --arg sha "$GITHUB_SHA" '
        any(.jobs[]; .name == "Pre-release live acceptance"
          and .head_sha == $sha and .conclusion == "success"
          and any(.steps[]; .name == "Run live acceptance with the existing test credential"
            and .conclusion == "success"))' >/dev/null || {
    echo "Missing successful pre-tag live acceptance job." >&2
    exit 1
}
echo "Confirmed pre-tag live acceptance run $run on $GITHUB_SHA."
