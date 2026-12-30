#!/usr/bin/env bash

set -euo pipefail

fixture_key="ttsb_TEST_FIXTURE_SECRET_NEVER_REAL"
stderr_sentinel="HARNESS_PRIVATE_STDERR_SENTINEL_7Q9X"
tmp_dir="$(mktemp -d /tmp/ttsbuddy-privacy-test.XXXXXX)"
trap 'rm -rf "$tmp_dir"' EXIT

fake_binary="$tmp_dir/ttsbuddy"
cat >"$fake_binary" <<'EOF'
#!/usr/bin/env bash

case "$*" in
    "auth --help")
        echo "login"
        ;;
    "auth status")
        echo "HARNESS_PRIVATE_STDERR_SENTINEL_7Q9X" >&2
        exit 2
        ;;
    "auth logout"|"auth logout --local-only")
        echo "Already signed out"
        ;;
    "--json auth logout")
        echo '{}'
        ;;
esac
EOF
chmod +x "$fake_binary"

output="$({
    AUTH_ONLY=1 \
        BINARY=/usr/bin/true \
        TTSBUDDY_API_KEY="$fixture_key" \
        ./tests/acceptance_test.sh
} 2>&1 || true)"

if [[ "$output" == *"${fixture_key:0:15}"* ]]; then
    echo "acceptance harness exposed API key material" >&2
    exit 1
fi

if [[ "$output" != *"API Key:    set (redacted)"* ]]; then
    echo "acceptance harness did not report a redacted API key" >&2
    exit 1
fi

failure_output="$({
    AUTH_ONLY=1 BINARY="$fake_binary" ./tests/acceptance_test.sh
} 2>&1 || true)"

if [[ "$failure_output" != *"AUTH.2 signed-out status: expected exit 1, got 2"* ]]; then
    echo "acceptance privacy fixture did not exercise the failure path" >&2
    exit 1
fi

if [[ "$failure_output" == *"$stderr_sentinel"* ]]; then
    echo "acceptance harness exposed raw command stderr" >&2
    exit 1
fi

echo "acceptance harness keeps credentials and raw stderr private"

unset ACCEPTANCE_GATE TTSBUDDY_REPLAY_ONLY TTSBUDDY_ACCEPTANCE_MAX_MINUTES
# Exercise release helpers without starting the live acceptance suite.
source ./tests/acceptance_test.sh
TB_OUT="$tmp_dir"
ACCEPTANCE_RUN_ID=fixture
RATE_LIMITED_COUNT=0
POST_DELAY=0
sleep() { printf '%s\n' "$1" >>"$tmp_dir/delays"; }

printf '<html>error</html>\n' >"$tmp_dir/error.mp3"
if is_audio_file "$tmp_dir/error.mp3"; then
    echo "acceptance harness accepted HTML as audio" >&2
    exit 1
fi

mock_post() {
    printf '%s\n' "$*" >>"$tmp_dir/$1.calls"
    if [ "$(wc -l <"$tmp_dir/$1.calls")" -eq 1 ]; then
        case "$1" in
            json) echo '{"success":false,"error":{"reason":"RATE_LIMITED","retryable":true,"retry_after_seconds":9}}' ;;
            text) echo "Error: rate limited. Please wait and try again." >&2 ;;
            terminal) echo '{"success":false,"error":{"reason":"RATE_LIMITED","retryable":false}}' ;;
            status) echo '{"success":false,"error":{"reason":"RATE_LIMITED","retryable":true,"action":{"type":"status"}}}' ;;
        esac
        return 1
    fi
    echo "complete"
}

for mode in terminal status; do
    if post_with_retry "$mode" "$tmp_dir/result" mock_post "$mode" >/dev/null; then
        echo "acceptance harness retried a $mode response" >&2
        exit 1
    fi
    [ "$(wc -l <"$tmp_dir/$mode.calls")" -eq 1 ]
done
: >"$tmp_dir/delays"
for mode in json text; do
    post_with_retry "$mode" "$tmp_dir/result" mock_post "$mode" >/dev/null
    [ "$(cat "$tmp_dir/result")" = complete ]
    [ "$(grep -Fxc "$mode --idempotency-key accept-test-fixture-$mode" "$tmp_dir/$mode.calls")" -eq 2 ]
done
[ "$RATE_LIMITED_COUNT" -eq 2 ]
[ "$(cat "$tmp_dir/delays")" = "$(printf '0\n9\n0\n0\n')" ]
echo "acceptance harness rejects fake MP3s and retries only throttled submissions with the same key"

# A failed or skipped dispatch, another commit, or an expired receipt cannot
# authorize the tag workflow. Replace gh and curl throughout this fixture.
export GITHUB_SHA=0123456789012345678901234567890123456789
export GITHUB_REPOSITORY=ngelik/ttsbuddy-cli
export TTSBUDDY_API_KEY
TTSBUDDY_API_KEY="ttsb_$(printf '%08d_%048d' 0 0)"
ACCEPTANCE_RUN_ID=$(acceptance_seed "$GITHUB_SHA")
[[ "$ACCEPTANCE_RUN_ID" =~ ^[a-f0-9]{40}$ ]]
[[ "$ACCEPTANCE_RUN_ID" == "$(acceptance_seed "$GITHUB_SHA")" ]]
[[ "$ACCEPTANCE_RUN_ID" != "$(acceptance_seed 1123456789012345678901234567890123456789)" ]]
[[ "$ACCEPTANCE_RUN_ID" != "$(TTSBUDDY_API_KEY="ttsb_$(printf '%08d_%048d' 1 1)" acceptance_seed "$GITHUB_SHA")" ]]

cat >"$tmp_dir/gh" <<'GH'
#!/usr/bin/env bash
if [[ "$2" == */runs/99/jobs ]]; then
  jq -n '{jobs:[{name:"Pre-release live acceptance",head_sha:env.GITHUB_SHA,conclusion:env.RESULT,
    steps:[{name:"Run live acceptance with the existing test credential",conclusion:"success"}]}]}'
else
  jq -n '{workflow_runs:[{id:99,head_sha:env.VERIFIED_SHA,event:"workflow_dispatch",head_branch:"main",
     actor:{login:"ngelik"},head_repository:{full_name:env.GITHUB_REPOSITORY},conclusion:"success",
     created_at:((now-(env.AGE|tonumber))|todateiso8601)}]}'
fi
GH
chmod 700 "$tmp_dir/gh"
export PATH="$tmp_dir:$PATH" VERIFIED_SHA="$GITHUB_SHA" RESULT=success AGE=45
bash tests/verify-pretag.sh >/dev/null
if RESULT=skipped bash tests/verify-pretag.sh >/dev/null 2>&1 ||
    VERIFIED_SHA=other bash tests/verify-pretag.sh >/dev/null 2>&1 ||
    AGE=14401 bash tests/verify-pretag.sh >/dev/null 2>&1; then
    echo "accepted mismatched pre-tag evidence" >&2
    exit 1
fi

TB_CONFIG_DIR="$tmp_dir"
fixture_id="12345678-1234-1234-1234-123456789012"
printf '{"job_id":"%s"}' "$fixture_id" >"$tmp_dir/last_job.json"
curl() {
    [[ "$*" != *"$TTSBUDDY_API_KEY"* ]] || return 1
    if [[ "$*" == *metadata_only=true* ]]; then
        [[ "$(cat)" == "Authorization: Bearer $TTSBUDDY_API_KEY" ]] || return 1
        printf '{"job_id":"%s","success":true,"status":"completed","billing":{"mode":"subscription","estimated_cost_cents":0,"monthly_minutes_limit":10,"monthly_minutes_remaining":%s},"meta":%s}' \
            "$fixture_id" "$remaining" "$mock_meta"
    else
        printf 'X-TTSBuddy-Replay-Only: supported\r\n%s\r\n' "$max_header" >"$TB_OUT/headers"
        printf 401
    fi
}
anchor=$fixture_id
remaining=3
max_header=""
if require_acceptance_server; then exit 1; fi
max_header="X-TTSBuddy-Max-Minutes: supported"
require_acceptance_server
mock_meta='{"speech_controls":{"profile":"russian_speech","requested_delivery":"auto","preparation":"prepared","prepared":{"prosody":true}}}'
verify_acceptance_case p2
if verify_acceptance_case p4 || accepted_metadata "12345678-1234-1234-1234-123456789013"; then exit 1; fi
mock_meta='{"speech_controls":{"profile":"russian_speech","preparation":"manual","prepared":{"pause_ms":200}}}'
verify_acceptance_case p3
mock_meta='{"speech_controls":{"profile":"english_speech","preparation":"manual","prepared":{"prosody":true}}}'
verify_acceptance_case p5
mock_meta='{"speech_controls":{"profile":"english_speech","requested_delivery":"auto","preparation":"prepared","prepared":{"prosody":true}}}'
verify_acceptance_case p4
FAIL=0
record_limits() {
    echo "${TTSBUDDY_ACCEPTANCE_MAX_MINUTES:-none}:${TTSBUDDY_REPLAY_ONLY:-false}:$2" >>"$tmp_dir/gates"
}
mock_meta='{"speech_controls":{"profile":"english_speech","preparation":"ordinary"}}'
if (ACCEPTANCE_GATE=pretag remaining=2.99 run_live_case p1 "$tmp_dir/result" record_limits >/dev/null 2>&1); then exit 1; fi
[[ ! -e "$tmp_dir/gates" ]]
ACCEPTANCE_GATE=pretag run_live_case p1 "$tmp_dir/result" record_limits >/dev/null
ACCEPTANCE_GATE=replay TTSBUDDY_REPLAY_ONLY=true run_live_case p1 "$tmp_dir/result" record_limits >/dev/null
mock_meta='{"translated":true,"target_language":"ru"}'
ACCEPTANCE_GATE=pretag run_live_case w1 "$tmp_dir/result" record_limits >/dev/null
[ "$(cat "$tmp_dir/gates")" = "0.2:false:accept-test-$ACCEPTANCE_RUN_ID-p1
none:true:accept-test-$ACCEPTANCE_RUN_ID-p1
1.5:false:accept-test-$ACCEPTANCE_RUN_ID-w1" ]
if (ACCEPTANCE_GATE=replay run_live_case p1 "$tmp_dir/result" record_limits >/dev/null); then exit 1; fi
[ "$(wc -l < "$tmp_dir/gates")" -eq 3 ]
echo "pre-tag authority, deployment support, scope, metadata and replay limits verified offline"
