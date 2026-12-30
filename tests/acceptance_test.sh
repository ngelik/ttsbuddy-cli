#!/usr/bin/env bash
# Acceptance tests for ttsbuddy CLI.
# Runs against the live API using the installed or dev-built binary.
#
# Usage:
#   AUTH_ONLY=1 BINARY=bin/ttsbuddy ./tests/acceptance_test.sh
#   TTSBUDDY_API_KEY=ttsb_... ./tests/acceptance_test.sh
#   BINARY=bin/ttsbuddy TTSBUDDY_API_KEY=ttsb_... ./tests/acceptance_test.sh
#
# Requires: jq, file, ttsbuddy binary on $PATH or BINARY set

is_audio_file() {
    local path="$1"
    # Do not match the .mp3 extension in the filename reported by file.
    [ -s "$path" ] && [ "$(file -b --mime-type "$path" 2>/dev/null)" = audio/mpeg ] || return 1
    if command -v ffmpeg >/dev/null; then
        ffmpeg -nostdin -v error -xerror -f mp3 -i "$path" -map 0:a:0 -f null - >/dev/null 2>&1
    fi
}

# One key per test, reused across attempts. Replay stdin via a function so
# each attempt receives the same input. A status recovery is not a new POST.
post_with_retry() {
    local case_id="$1" output="$2" rc delay
    shift 2
    set -- "$@" --idempotency-key "accept-test-${ACCEPTANCE_RUN_ID}-$case_id"
    echo "    ⏳ waiting ${POST_DELAY}s..."
    sleep "$POST_DELAY"
    release_preflight || return 1
    if "$@" >"$output" 2>"$TB_OUT/_stderr"; then
        return 0
    else
        rc=$?
    fi

    delay=$POST_DELAY
    if ! grep -q '^Error: rate limited[.]' "$TB_OUT/_stderr"; then
        # In JSON mode errors go to stdout, with retry policy in the envelope.
        delay=$(jq -er --argjson pace "$POST_DELAY" '
            select(.success == false and .error.reason == "RATE_LIMITED"
                and .error.retryable == true
                and (.error.action.type == null or .error.action.type == "retry_submission"))
            | [.error.retry_after_seconds // 0, $pace] | max
        ' "$output" 2>/dev/null) || return "$rc"
        [[ "$delay" =~ ^[0-9]+$ ]] || return "$rc"
    fi
    if [ "$RATE_LIMITED_COUNT" -ge 2 ]; then
        echo "    Too many rate limits. Check POST pacing."
        return "$rc"
    fi
    RATE_LIMITED_COUNT=$((RATE_LIMITED_COUNT + 1))
    echo "    🔄 rate limited, retrying after ${delay}s..."
    sleep "$delay"
    release_preflight || return 1
    "$@" >"$output" 2>"$TB_OUT/_stderr"
}

# Live releases may add, rename or retire Russian speakers independently.
deployed_catalog_count() {
    jq -er '
        def russian_speakers:
            [.[] | select(.language_code == "ru")]
            | length > 0 and all(.[];
                (.id | test("^(ru_[mf]|voice:ru-[a-z0-9-]+)$"))
                and (.locale_code | test("^ru(-[a-z]{2})?$"))
                and (.preview_url | test("^/audio/samples/[A-Za-z0-9_-]+[.]mp3([?]v=[a-f0-9]{8,64})?$")));
        select(
            length > 0 and length <= 4096 and russian_speakers
            and all(.[]; .engine == "hosted" and (.name | length > 0)
                and (.language_code | test("^[a-z]{2,3}$"))
                and (.id | test("^(voice:[a-z0-9-]+|st_[mf][1-5]|ru_[mf])$"))
                and .min_speed >= 0.5 and .max_speed <= 1.5
                and .min_speed <= .recommended_speed and .recommended_speed <= .max_speed)
            and (unique_by([.id, .language_code]) | length) == length
            and (group_by(.language_code) | all(.[]; map(select(.is_default == true)) | length == 1))
            and any(.[]; .language_code == "en")
        ) | length
    '
}

# Scope the deterministic keys to the reviewed SHA and QA credential. Never
# print the seed, keys, account identifiers, job IDs or ticket-bearing URLs.
acceptance_seed() {
    [[ "$1" =~ ^[a-f0-9]{40}$ && "$TTSBUDDY_API_KEY" =~ ^ttsb_[a-f0-9]{8}_[a-f0-9]{48}$ ]] || return 1
    printf 'cli-live-v1:%s:%s' "$1" "$TTSBUDDY_API_KEY" | sha256sum | cut -c1-40
}

# The tagged binary can only redeem existing, owner-matched, completed work.
# Older servers must reject the replay method even if they ignore the header.
require_acceptance_server() {
    local status
    status=$(curl -qsS --max-time 15 -D "$TB_OUT/headers" -o /dev/null -w '%{http_code}' \
        https://www.ttsbuddy.com/v1/agent-tts) || return 1
    [ "$status" = 401 ] &&
        grep -Eiq '^x-ttsbuddy-replay-only:[[:space:]]*supported[[:space:]]*$' "$TB_OUT/headers" &&
        grep -Eiq '^x-ttsbuddy-max-minutes:[[:space:]]*supported[[:space:]]*$' "$TB_OUT/headers"
}

# Read the owner-scoped record without redeeming a download ticket.
accepted_metadata() {
    local id=$1
    [[ "$id" =~ ^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$ ]] || return 1
    printf 'Authorization: Bearer %s\n' "$TTSBUDDY_API_KEY" |
        curl -qfsS --max-time 20 -H @- "https://www.ttsbuddy.com/v1/agent-tts?id=$id&metadata_only=true" |
        jq -e --arg id "$id" 'select(.job_id == $id and .success == true and .status == "completed"
            and .audio_url == null and .billing.mode == "subscription" and .billing.estimated_cost_cents == 0)'
}

# Recheck ownership and the current allowance after pacing, before each
# submission. The API also bounds admission after any webpage translation.
release_preflight() {
    [[ -n "${ACCEPTANCE_GATE:-}" ]] || return 0
    require_acceptance_server || return 1
    [[ "$ACCEPTANCE_GATE" == pretag ]] || return 0
    accepted_metadata "$anchor" | jq -e --argjson minimum "$remaining_minimum" '
        .billing | has("monthly_minutes_limit") and has("monthly_minutes_remaining") and
        ((.monthly_minutes_limit == null and .monthly_minutes_remaining == null)
          or (.monthly_minutes_remaining | numbers | . >= $minimum))' >/dev/null ||
        { echo "Could not verify the approved QA account and included allowance." >&2; return 1; }
}

verify_acceptance_case() {
    local job
    job=$(jq -er '.job_id | strings' "$TB_CONFIG_DIR/last_job.json") || return 1
    accepted_metadata "$job" | jq -e --arg case "$1" '
        .meta.speech_controls as $s |
        if $case == "w1" then
            .meta.target_language == "ru" and .meta.translated == true and $s == null
        else
            ($s.profile == (if ($case == "p2" or $case == "p3") then "russian_speech" else "english_speech" end))
            and (if $case == "p1" then $s.preparation == "ordinary"
                 elif $case == "p2" or $case == "p4" then
                    $s.requested_delivery == "auto" and $s.preparation == "prepared" and $s.prepared.prosody == true
                 elif $case == "p3" then $s.preparation == "manual" and $s.prepared.pause_ms == 200
                 elif $case == "p5" then $s.preparation == "manual" and $s.prepared.prosody == true
                 else false end)
        end' >/dev/null
}

# Five direct jobs at ≤0.2 minutes plus one translated page at ≤1.5.
# The API checks the prepared page length before creating a reservation.
run_live_case() {
    local case_id=$1
    if [[ -n "${ACCEPTANCE_GATE:-}" ]]; then
        case "$case_id" in p[1-5]|w1) ;; *) exit 1 ;; esac
        [[ "$ACCEPTANCE_GATE" == pretag || ( "$ACCEPTANCE_GATE" == replay && "${TTSBUDDY_REPLAY_ONLY:-}" == true ) ]] || exit 1
        if [[ "$ACCEPTANCE_GATE" == pretag ]]; then
            local TTSBUDDY_ACCEPTANCE_MAX_MINUTES=0.2 remaining_minimum
            case "$case_id" in
                p1) remaining_minimum=3 ;;
                p2) remaining_minimum=2.8 ;;
                p3) remaining_minimum=2.6 ;;
                p4) remaining_minimum=2.4 ;;
                p5) remaining_minimum=2.2 ;;
                w1) remaining_minimum=2 ;;
            esac
            [[ "$case_id" != w1 ]] || TTSBUDDY_ACCEPTANCE_MAX_MINUTES=1.5
            export TTSBUDDY_ACCEPTANCE_MAX_MINUTES
        fi
        if [[ "$FAIL" != 0 ]] || ! post_with_retry "$@" || ! verify_acceptance_case "$case_id"; then
            echo "Release case $case_id failed. Reconcile before attempting another submission." >&2
            exit 1
        fi
        return 0
    fi
    post_with_retry "$@"
}

# The offline harness tests source only the helpers above.
if [[ "${BASH_SOURCE[0]}" != "$0" ]]; then
    return 0
fi

set -uo pipefail
umask 077

BINARY="${BINARY:-ttsbuddy}"
AUTH_ONLY="${AUTH_ONLY:-0}"
POST_DELAY="${POST_DELAY:-65}"
PASS=0
FAIL=0
SKIP=0
TOTAL=0
RATE_LIMITED_COUNT=0

# --- Setup ---

if ! command -v "$BINARY" &>/dev/null && [ ! -x "$BINARY" ]; then
    echo "❌ Binary not found: $BINARY"
    exit 2
fi

if ! command -v file &>/dev/null; then
    echo "❌ file not found. Install it first."
    exit 2
fi

if ! command -v jq &>/dev/null; then
    echo "❌ jq not found. Install it first."
    exit 2
fi

TB_CONFIG_DIR="$(mktemp -d /tmp/ttsbuddy-accept-config.XXXXXX)"
TB_OUT="$(mktemp -d /tmp/ttsbuddy-out.XXXXXX)"
ACCEPTANCE_RUN_ID="$(date +%Y%m%d%H%M%S)-$$-$RANDOM"
trap 'rm -rf "$TB_CONFIG_DIR" "$TB_OUT"' EXIT

tb() { TTSBUDDY_CONFIG_DIR="$TB_CONFIG_DIR" "$BINARY" "$@"; }

# Captured job_id for status tests
JOB_ID=""

echo ""
echo "=== TTSBuddy CLI Acceptance Tests ==="
echo "Binary:     $BINARY ($(command -v "$BINARY" 2>/dev/null || echo "$BINARY"))"
if [ -n "${TTSBUDDY_API_KEY:-}" ]; then
    echo "API Key:    set (redacted)"
else
    echo "API Key:    not set"
fi
echo "POST delay: ${POST_DELAY}s"
echo "Config dir: $TB_CONFIG_DIR"
echo "TB_OUT:     $TB_OUT"
echo ""

# --- Helpers ---

pass() {
    PASS=$((PASS + 1))
    TOTAL=$((TOTAL + 1))
    echo "  ✅ $1"
}

fail() {
    FAIL=$((FAIL + 1))
    TOTAL=$((TOTAL + 1))
    echo "  ❌ $1: $2"
}

skip() {
    SKIP=$((SKIP + 1))
    TOTAL=$((TOTAL + 1))
    echo "  ⏭️  $1: $2"
}

print_summary() {
    echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
    echo "📊 Results: $PASS/$TOTAL passed"
    if [ "$SKIP" -gt 0 ]; then
        echo "⏭️  $SKIP skipped"
    fi
    if [ "$RATE_LIMITED_COUNT" -gt 0 ]; then
        echo "🔄 $RATE_LIMITED_COUNT rate-limit retries"
    fi
    if [ "$FAIL" -gt 0 ]; then
        echo "❌ $FAIL test(s) failed"
        return 1
    fi
    echo "✅ All tests passed"
}

# run_test <id> <expected_exit> <cmd...>
run_test() {
    local id="$1" expected="$2"
    shift 2
    set +e
    "$@" >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
    local actual=$?
    set -e
    if [ "$actual" -eq "$expected" ]; then
        pass "$id"
    else
        fail "$id" "expected exit $expected, got $actual"
    fi
}

# run_test_stdout <id> <expected_exit> <substr> <cmd...>
run_test_stdout() {
    local id="$1" expected="$2" substr="$3"
    shift 3
    set +e
    "$@" >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
    local actual=$?
    set -e
    if [ "$actual" -ne "$expected" ]; then
        fail "$id" "expected exit $expected, got $actual"
        return
    fi
    if grep -q "$substr" "$TB_OUT/_stdout"; then
        pass "$id"
    else
        fail "$id" "stdout missing '$substr'"
    fi
}

# run_test_stderr <id> <expected_exit> <substr> <cmd...>
run_test_stderr() {
    local id="$1" expected="$2" substr="$3"
    shift 3
    set +e
    "$@" >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
    local actual=$?
    set -e
    if [ "$actual" -ne "$expected" ]; then
        fail "$id" "expected exit $expected, got $actual"
        return
    fi
    if grep -q "$substr" "$TB_OUT/_stderr"; then
        pass "$id"
    else
        fail "$id" "stderr missing '$substr'"
    fi
}

# run_test_json <id> <cmd...> — checks exit 0 + valid JSON on stdout
run_test_json() {
    local id="$1"
    shift
    set +e
    "$@" >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
    local actual=$?
    set -e
    if [ "$actual" -ne 0 ]; then
        fail "$id" "expected exit 0, got $actual"
        return
    fi
    if jq -e . "$TB_OUT/_stdout" >/dev/null 2>&1; then
        pass "$id"
    else
        fail "$id" "stdout is not valid JSON"
    fi
}

post_test() {
    local id="$1" case_id="$2"
    shift 2
    if run_live_case "$case_id" "$TB_OUT/_stdout" "$@"; then
        pass "$id"
    else
        fail "$id" "expected exit 0, got $?"
    fi
}

# ============================================================
# AUTH. Safe signed-out lifecycle (never calls a live service)
# ============================================================

echo "📋 AUTH. Signed-out and local-only lifecycle"
run_test_stdout "AUTH.1 auth --help" 0 "login" tb auth --help
run_test_stderr "AUTH.2 signed-out status" 1 "Not signed in" tb auth status
run_test_stdout "AUTH.3 signed-out logout" 0 "Already signed out" tb auth logout
run_test_json "AUTH.4 signed-out logout --json" tb --json auth logout
run_test_stdout "AUTH.5 signed-out logout --local-only" 0 "Already signed out" tb auth logout --local-only
set +e
tb auth email start --json >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
auth_start_exit=$?
set -e
if [ "$auth_start_exit" -eq 2 ] && [ ! -s "$TB_OUT/_stderr" ] && jq -e '.success == false and .error.reason == "INVALID_ARGUMENT"' "$TB_OUT/_stdout" >/dev/null 2>&1; then
    pass "AUTH.6 email start JSON validation"
else
    fail "AUTH.6 email start JSON validation" "expected exit 2, one JSON document, and no prompt"
fi
set +e
printf '123456\n' | tb auth email verify --challenge-id 00000000000000000000000000000000 --code-stdin --json >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
auth_verify_exit=$?
set -e
if [ "$auth_verify_exit" -eq 1 ] && [ ! -s "$TB_OUT/_stderr" ] && jq -e '.success == false and .error.reason == "NO_PENDING_CHALLENGE"' "$TB_OUT/_stdout" >/dev/null 2>&1; then
    pass "AUTH.7 email verify recovery JSON"
else
    fail "AUTH.7 email verify recovery JSON" "expected no-pending challenge recovery document"
fi
set +e
TTSBUDDY_API_KEY="" tb doctor --json >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
doctor_exit=$?
set -e
if [ "$doctor_exit" -eq 1 ] && [ ! -s "$TB_OUT/_stderr" ] && jq -e '.ready == false and (.next_actions | length) > 0' "$TB_OUT/_stdout" >/dev/null 2>&1; then
    pass "AUTH.8 doctor signed-out JSON"
else
    fail "AUTH.8 doctor signed-out JSON" "expected exit 1 and actionable JSON report"
fi
echo ""

if [ "$AUTH_ONLY" = "1" ]; then
    print_summary
    exit $?
fi

if [ "$AUTH_ONLY" != "0" ]; then
    echo "❌ AUTH_ONLY must be 0 or 1."
    exit 2
fi

if [ -z "${TTSBUDDY_API_KEY:-}" ]; then
    echo "❌ TTSBUDDY_API_KEY not set. Export it first, or use AUTH_ONLY=1."
    exit 2
fi

if [[ -n "${ACCEPTANCE_GATE:-}" ]]; then
    [[ "${GITHUB_ACTIONS:-}" == true && "$GITHUB_REPOSITORY" == "ngelik/ttsbuddy-cli" &&
        "$GITHUB_SHA" == "$(git rev-parse HEAD)" && -z "${TTSBUDDY_API_URL:-}" &&
        -z "${TTSBUDDY_TTS_API_BASE_URL:-}" && -z "${TTSBUDDY_ALLOW_CUSTOM_API_URL:-}" ]] || exit 1
    ACCEPTANCE_RUN_ID=$(acceptance_seed "$GITHUB_SHA") || exit 1
    require_acceptance_server || { echo "Live server lacks bounded acceptance." >&2; exit 1; }
    unset TTSBUDDY_REPLAY_ONLY TTSBUDDY_ACCEPTANCE_MAX_MINUTES
    case "$ACCEPTANCE_GATE" in
        pretag)
            [[ "$GITHUB_EVENT_NAME" == workflow_dispatch && "$GITHUB_REF" == refs/heads/main ]] || exit 1
            anchor=$(jq -er '.inputs.acceptance_job_id | strings' "$GITHUB_EVENT_PATH") || exit 1
            ;;
        replay)
            [[ "$GITHUB_EVENT_NAME" == push && "$GITHUB_REF" == refs/tags/v* ]] || exit 1
            export TTSBUDDY_REPLAY_ONLY=true
            ;;
        *) exit 1 ;;
    esac
fi

# --- Seed config ---

echo "📋 Setup"
if ! tb voices --language en --recommended --json >"$TB_OUT/deployed-english.json" 2>"$TB_OUT/_stderr"; then
    echo "❌ Could not verify the deployed English voice catalog."
    exit 1
fi
deployed_voice=$(jq -er '.[0].id // empty' "$TB_OUT/deployed-english.json") || {
    echo "❌ English synthesis is paused; release acceptance requires a working English route."
    exit 1
}
if ! tb voices --all --json >"$TB_OUT/deployed-voices.json" 2>"$TB_OUT/_stderr" ||
    ! deployed_count=$(deployed_catalog_count <"$TB_OUT/deployed-voices.json" 2>/dev/null); then
    echo "❌ Could not verify the deployed voice catalog."
    exit 1
fi
english_engine=$(jq -er --arg id "$deployed_voice" '.[] | select(.language_code == "en" and .id == $id) | .engine' "$TB_OUT/deployed-voices.json")
alternate_voice=$(jq -er --arg id "$deployed_voice" '[.[] | select(.language_code == "en" and .id != $id) | .id][0] // $id' "$TB_OUT/deployed-voices.json")
echo "  Deployed English engine: $english_engine"
# A real credential must never be passed to a subprocess on argv.
tb config set key "ttsb_$(printf '%08d_%048d' 0 0)" >/dev/null 2>&1
tb config set voice "$deployed_voice" >/dev/null 2>&1
tb config set speed 1.25 >/dev/null 2>&1
tb config set timeout 30s >/dev/null 2>&1
tb config set output_dir "$TB_OUT" >/dev/null 2>&1
echo "  Config seeded in $TB_CONFIG_DIR"

# Create markdown fixture
cat > "$TB_OUT/test.md" <<'MDEOF'
# Test Document
This is **bold** with a [link](https://example.com).
Are you ready?
MDEOF
echo "  Markdown fixture created"
echo ""

# ============================================================
# A. Command Surface, Help, and Docs
# ============================================================

echo "📋 A. Command Surface"
run_test_stdout "A.1 version" 0 "ttsbuddy" tb version
run_test_json   "A.2 version --json" tb version --json
run_test_stdout "A.3 --version" 0 "ttsbuddy" tb --version
run_test_stdout "A.4 --help" 0 "completion" tb --help
run_test_stdout "A.5 speak --help" 0 "idempotency-key" tb speak --help
run_test_stdout "A.5b web --help" 0 "webpage" tb web --help
run_test "A.6a status --help" 0 tb status --help
run_test "A.6b voices --help" 0 tb voices --help
run_test "A.6c config --help" 0 tb config --help
run_test "A.6d completion --help" 0 tb completion --help

set +e
tb completion zsh >"$TB_OUT/_stdout" 2>/dev/null
local_exit=$?
set -e
if [ "$local_exit" -eq 0 ] && [ -s "$TB_OUT/_stdout" ]; then
    pass "A.7 completion zsh"
else
    fail "A.7 completion zsh" "exit $local_exit or empty output"
fi

skip "A.8 doc check" "manual — compare README against actual behavior"
echo ""

# ============================================================
# B. Config and Precedence
# ============================================================

echo "📋 B. Config and Precedence"
run_test_stdout "B.1 config" 0 "1.25" tb config
run_test_json   "B.2 config --json" tb config --json
run_test_stdout "B.3 config get key" 0 "_..." tb config get key
run_test_stdout "B.4 config get voice" 0 "$deployed_voice" tb config get voice
run_test_stdout "B.5 config get speed" 0 "1.25" tb config get speed
run_test_stdout "B.6 config get timeout" 0 "30s" tb config get timeout

# B.7: set voice, verify, reset
tb config set voice "$alternate_voice" >/dev/null 2>&1
set +e
val=$(tb config get voice 2>/dev/null)
set -e
if [ "$val" = "$alternate_voice" ]; then pass "B.7 set/get voice"; else fail "B.7 set/get voice" "got '$val'"; fi
tb config set voice "$deployed_voice" >/dev/null 2>&1

# B.8: set speed, verify, reset
tb config set speed 0.9 >/dev/null 2>&1
set +e
val=$(tb config get speed 2>/dev/null)
set -e
if [ "$val" = "0.9" ]; then pass "B.8 set/get speed"; else fail "B.8 set/get speed" "got '$val'"; fi
tb config set speed 1.25 >/dev/null 2>&1

run_test "B.9 speed 3.0" 2 tb config set speed 3.0
run_test "B.10 speed junk" 2 tb config set speed 1.0junk
run_test "B.11 timeout garbage" 2 tb config set timeout garbage
run_test "B.12 unknown key" 2 tb config set bogus value
run_test "B.13 bad key format" 2 tb config set key badformat
run_test "B.14 get nonexistent" 2 tb config get nonexistent

# B.15: env override
set +e
val=$(TTSBUDDY_VOICE="$alternate_voice" tb config get voice 2>/dev/null)
set -e
if [ "$val" = "$alternate_voice" ]; then pass "B.15 env override"; else fail "B.15 env override" "got '$val'"; fi

# B.16: fresh isolated config smoke
FRESH_CONFIG_DIR="$(mktemp -d /tmp/ttsbuddy-fresh-config.XXXXXX)"
set +e
TTSBUDDY_CONFIG_DIR="$FRESH_CONFIG_DIR" "$BINARY" version >/dev/null 2>&1 && \
TTSBUDDY_CONFIG_DIR="$FRESH_CONFIG_DIR" "$BINARY" --help >/dev/null 2>&1 && \
TTSBUDDY_CONFIG_DIR="$FRESH_CONFIG_DIR" "$BINARY" voices >/dev/null 2>&1 && \
TTSBUDDY_CONFIG_DIR="$FRESH_CONFIG_DIR" "$BINARY" completion zsh >/dev/null 2>&1
fresh_exit=$?
set -e
rm -rf "$FRESH_CONFIG_DIR"
if [ "$fresh_exit" -eq 0 ]; then pass "B.16 fresh isolated config"; else fail "B.16 fresh isolated config" "exit $fresh_exit"; fi
echo ""

# ============================================================
# C. Voices
# ============================================================

echo "📋 C. Voices"

set +e
tb voices --offline >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
voices_exit=$?
set -e
if [ "$voices_exit" -eq 0 ]; then
    count=$(tail -n +3 "$TB_OUT/_stdout" | wc -l | tr -d ' ')
    if [ "$count" -gt 0 ] \
        && ! grep -Eq '(^|[[:space:]])(F1|M1)([[:space:]]|$)' "$TB_OUT/_stdout"; then
        pass "C.1 offline voices ($count rows)"
    else
        fail "C.1 voices" "expected offline rows with named voices and no raw F1/M1 labels, got $count"
    fi
else
    fail "C.1 voices" "exit $voices_exit"
fi

set +e
tb voices --offline --json >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
set -e
if jq -e '
    length > 0 and (unique_by([.id, .language_code]) | length) == length
    and all(.[]; .engine == "hosted" and (.name | length > 0))
    and all(.[]; .name != "F1" and .name != "M1" and (has("quality") | not))
' "$TB_OUT/_stdout" >/dev/null 2>&1; then
    pass "C.2 voices --json (retained native names)"
else
    fail "C.2 voices --json" "invalid JSON or incorrect retained catalog"
fi

# Live discovery must match the deployed stage captured before any synthesis.
if tb voices --all >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"; then
    count=$(tail -n +3 "$TB_OUT/_stdout" | wc -l | tr -d ' ')
    if [ "$count" -eq "$deployed_count" ] &&
        grep -Fq -- "$deployed_voice" "$TB_OUT/_stdout" &&
        ! grep -Eq '(^|[[:space:]])(F1|M1)([[:space:]]|$)' "$TB_OUT/_stdout"; then
        pass "C.3 voices --all (deployed native names)"
    else
        fail "C.3 voices --all" "deployed rows or native names did not match"
    fi
else
    fail "C.3 voices --all" "live voice discovery did not complete"
fi

if tb voices --all --json >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr" &&
    [ ! -s "$TB_OUT/_stderr" ] &&
    observed_count=$(deployed_catalog_count <"$TB_OUT/_stdout" 2>/dev/null) &&
    [ "$observed_count" = "$deployed_count" ] &&
    cmp -s "$TB_OUT/deployed-voices.json" "$TB_OUT/_stdout"; then
    pass "C.4 voices --all --json (verified neutral catalog)"
else
    fail "C.4 voices --all --json" "invalid deployed catalog or unexpected diagnostic"
fi
echo ""

# ============================================================
# D. Non-POST Input Validation
# ============================================================

echo "📋 D. Input Validation"
run_test "D.1 no input" 2 tb speak
run_test "D.2 json + -o -" 2 tb speak --json -o - "test"
run_test "D.3 file not found" 2 tb speak -f /nonexistent
run_test "D.4 not regular file" 2 tb speak -f /tmp
echo ""

# ============================================================
# P. POST Tests (rate-limited, ~65s between each)
# ============================================================

# 5 POST tests covering distinct code paths. Server rate limit is 1 POST/min,
# so pacing must be >= 60s. Each test uses minimal text for fast TTS.
echo "📋 P. POST Tests (${POST_DELAY}s pacing, 5 tests)"
echo "  ⚠️  Estimated ~$((POST_DELAY * 5))s (~$((POST_DELAY * 5 / 60))min)"

# The config tests exercise arbitrary saved values. For synthesis, use speeds
# the two selected speakers actually advertise.
speaker_speed() {
    jq -er --arg id "$1" --argjson speed "$2" '
        .[] | select(.language_code == "en" and .id == $id)
        | if (.min_speed <= $speed and $speed <= .max_speed and
              (.speeds == null or (.speeds | index($speed) != null)))
          then $speed else .recommended_speed end' "$TB_OUT/deployed-voices.json"
}
tb config set speed "$(speaker_speed "$deployed_voice" 1.25)" >/dev/null 2>&1
alternate_speed=$(speaker_speed "$alternate_voice" 0.7)
RUSSIAN_VOICE=$(jq -er '[.[] | select(.language_code == "ru" and .is_default)] | if length == 1 then .[0].id else error("Expected one deployed Russian default") end' "$TB_OUT/deployed-voices.json") || exit 1
for language in en ru; do
    tb capabilities --language "$language" --json 2>"$TB_OUT/_stderr" |
        jq -e --arg lang "$language" '
          .catalog_revision and (.voices | length > 0) and
          all(.voices[]; .language_code == $lang and
              (.speech_controls.delivery | index("auto") != null) and
              (.speech_controls.speech_edits | index("prosody") != null))' >/dev/null ||
        { echo "Missing $language narration capabilities" >&2; exit 1; }
done
printf '%s\n' '[{"type":"pause","at":4,"duration_ms":200}]' >"$TB_OUT/ru-edits.json"

# P.1: file save + --quiet (covers: file output, --quiet suppresses stderr)
post_test "P.1 speak → file (quiet)" p1 tb speak "Hi" -o "$TB_OUT/t1.mp3" --quiet
file_exists=false
stderr_empty=false
[ -s "$TB_OUT/t1.mp3" ] && file_exists=true
[ ! -s "$TB_OUT/_stderr" ] && stderr_empty=true
if [ "$file_exists" = true ] && [ "$stderr_empty" = true ]; then
    pass "P.1 file exists + quiet"
else
    fail "P.1 file exists + quiet" "file_exists=$file_exists stderr_empty=$stderr_empty"
fi

# P.2: JSON output (covers: --json mode, captures job_id for status tests)
post_test "P.2 speak --json" p2 tb speak "Когда придёт поезд?" --language ru --voice "$RUSSIAN_VOICE" --delivery auto --json
cp "$TB_OUT/_stdout" "$TB_OUT/t2.json"
if jq -e '.status == "completed" and (.job_id | length > 0) and
    .meta.speech_controls.requested_delivery == "auto" and
    .meta.speech_controls.preparation == "prepared"' "$TB_OUT/t2.json" >/dev/null 2>&1; then
    JOB_ID=$(jq -r '.job_id' "$TB_OUT/t2.json")
    pass "P.2 valid JSON"
else
    fail "P.2 valid JSON" "missing completed auto narration evidence"
fi

# P.3: stdin pipe + --no-download (covers: stdin input, URL-only output)
speak_stdin() { printf 'Раз, два.\n' | tb speak - --language ru --voice "$RUSSIAN_VOICE" --speech-edits "$TB_OUT/ru-edits.json" --no-download "$@"; }
if run_live_case p3 "$TB_OUT/_stdout" speak_stdin; then
    pass "P.3 stdin + no-download"
    if grep -q '^https://' "$TB_OUT/_stderr" || {
        [ "${TTSBUDDY_ALLOW_CUSTOM_API_URL:-}" = "true" ] &&
        grep -Eq '^http://(127\.0\.0\.1|localhost|\[::1\])(:[0-9]+)?/' "$TB_OUT/_stderr"
    }; then
        pass "P.3 URL on stderr"
    else
        fail "P.3 URL on stderr" "no URL found"
    fi
else
    fail "P.3 stdin + no-download" "exit $?"
fi

# P.4: markdown file (covers: -f flag, .md preprocessing)
post_test "P.4 speak -f .md" p4 tb speak --delivery auto -f "$TB_OUT/test.md" -o "$TB_OUT/t4.mp3"
if is_audio_file "$TB_OUT/t4.mp3"; then pass "P.4 markdown audio"; else fail "P.4 markdown audio" "missing or invalid MP3"; fi

# P.5: stdout + custom voice/speed (covers: -o -, -v, -s, --idempotency-key)
if run_live_case p5 "$TB_OUT/t5.mp3" tb speak "Ready?" --language en --pitch 0.5 -v "$alternate_voice" -s "$alternate_speed" -o - &&
    is_audio_file "$TB_OUT/t5.mp3"; then
    pass "P.5 stdout + retained voice + speed"
else
    fail "P.5 stdout + retained voice + speed" "failed command or invalid MP3"
fi

# P.6: a fresh idempotency key must not admit a retired voice.
set +e
TTSBUDDY_REPLAY_ONLY=true tb speak "Retired voice rejection check" -v af_heart --idempotency-key "accept-test-${ACCEPTANCE_RUN_ID}-p6-retired" -o "$TB_OUT/t6-retired.mp3" >"$TB_OUT/_stdout" 2>"$TB_OUT/_stderr"
p6_exit=$?
set -e
if [ "$p6_exit" -ne 0 ] && grep -q "no longer available" "$TB_OUT/_stderr" && [ ! -s "$TB_OUT/t6-retired.mp3" ]; then
    pass "P.6 retired voice rejected before submission"
else
    fail "P.6 retired voice rejected before submission" "exit $p6_exit or output unexpectedly created"
fi
echo ""

# ============================================================
# W. Webpage Tests (live page, translation path)
# ============================================================

echo "📋 W. Webpage Tests"

echo "    Russian target voice: $RUSSIAN_VOICE"

# Exercise a short public docs article so release checks stay bounded as the index grows.
if run_live_case w1 "$TB_OUT/web-ru.json" tb web "https://www.ttsbuddy.com/docs/about/corrections-policy" \
    --language ru --voice "$RUSSIAN_VOICE" --json --no-download --timeout 10m &&
    jq -e '.audio_url or .status_url' "$TB_OUT/web-ru.json" >/dev/null 2>&1; then
    pass "W.1 docs webpage to Russian"
else
    fail "W.1 docs webpage to Russian" "failed command or missing audio/status URL"
fi

if jq -e '.meta.target_language == "ru"' "$TB_OUT/web-ru.json" >/dev/null 2>&1; then
    pass "W.2 target language metadata"
elif jq -e '.meta.target_language == null' "$TB_OUT/web-ru.json" >/dev/null 2>&1; then
    skip "W.2 target language metadata" "backend did not include optional webpage metadata"
else
    fail "W.2 target language metadata" "target language was not ru"
fi

if jq -e '.meta.translated == true' "$TB_OUT/web-ru.json" >/dev/null 2>&1; then
    pass "W.3 translation metadata"
elif jq -e '.meta.translated == null' "$TB_OUT/web-ru.json" >/dev/null 2>&1; then
    skip "W.3 translation metadata" "backend did not include optional translation metadata"
else
    fail "W.3 translation metadata" "translated was not true"
fi
echo ""

# ============================================================
# S. Status Tests (GET only, no pacing needed)
# ============================================================

echo "📋 S. Status Tests"

run_test "S.1 status (last job)" 0 tb status
run_test_json "S.2 status --json" tb status --json

if [ -n "$JOB_ID" ]; then
    run_test "S.3 status <id>" 0 tb status "$JOB_ID"
    run_test "S.4 status --watch" 0 tb status "$JOB_ID" --watch --timeout 30s
else
    skip "S.3 status <id>" "no job_id from P.2"
    skip "S.4 status --watch" "no job_id from P.2"
fi

run_test "S.5 status not found" 1 tb status 00000000-0000-0000-0000-000000000000
echo ""

# ============================================================
# Artifact Verification
# ============================================================

echo "📋 Artifact Verification"

# MP3 identification
if is_audio_file "$TB_OUT/t1.mp3"; then
    pass "V.1 t1.mp3 is audio"
else
    fail "V.1 t1.mp3 is audio" "$(file "$TB_OUT/t1.mp3" 2>&1)"
fi

if is_audio_file "$TB_OUT/t5.mp3"; then
    pass "V.2 t5.mp3 (stdout) is audio"
else
    fail "V.2 t5.mp3 (stdout) is audio" "$(file "$TB_OUT/t5.mp3" 2>&1)"
fi

# File listing
echo ""
echo "📁 Output files:"
ls -lh "$TB_OUT"/*.mp3 "$TB_OUT"/*.json 2>/dev/null
echo ""

# ============================================================
# Summary
# ============================================================

print_summary
