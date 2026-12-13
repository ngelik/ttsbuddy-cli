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
