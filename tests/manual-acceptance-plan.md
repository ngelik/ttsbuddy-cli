# Manual Acceptance Plan for Installed ttsbuddy CLI

## Summary

Use the Homebrew-installed binary in an isolated test home so the test does not mutate the operator's real `~/.ttsbuddy` config. Validate both product behavior and README/help alignment.

## Setup

Use a dedicated shell session with isolated paths:

```bash
export TB_HOME="$(mktemp -d /tmp/ttsbuddy-manual.XXXXXX)"
export TB_OUT="$(mktemp -d /tmp/ttsbuddy-out.XXXXXX)"
alias tb='HOME="$TB_HOME" ttsbuddy'
```

Run the safe signed-out authentication subset without any API key or live request:

```bash
make build
AUTH_ONLY=1 BINARY=bin/ttsbuddy ./tests/acceptance_test.sh
```

Seed the test config explicitly:

```bash
tb config set key 'ttsb_<real_test_key>'
tb config set voice nano:af_heart
tb config set speed 1.25
tb config set timeout 30s
tb config set output_dir "$TB_OUT"
```

Create markdown fixture:

```bash
cat > "$TB_OUT/test.md" <<'EOF'
# Test Document
This is **bold** with a [link](https://example.com).
The end.
EOF
```

For every test, capture separately:
- exit code
- stdout
- stderr
- created files, if any

Recommended wrapper pattern:

```bash
cmd='tb ...'
sh -c "$cmd" >case.stdout 2>case.stderr; echo $? >case.exit
```

## Local hosted Nano regression

Start the local agent API, both model workers, and object storage. Set `TTSBUDDY_API_KEY` to the isolated test account credential. Build the CLI and verify that FFmpeg is available. Choose a new output directory so the run retains its downloaded audio and receipt.

```bash
make build
python3 tests/local_nano_acceptance.py \
  --binary bin/ttsbuddy \
  --edge http://127.0.0.1:17842/functions/v1/agent-tts \
  --runner http://127.0.0.1:17840 \
  --out "$TB_OUT/nano"
```

The harness compares the offline and live inventories, renders and decodes all 28 English speakers and a French control, and checks downloaded bytes against storage and the provider's voice identity. It also exercises rejected language/voice pairs and replays an accepted request with its original idempotency key.

For historical audio, seed an owner-bound copy of an existing English job in the local database and storage. Supply `--historical-id` and `--historical-sha256` from that recording. Include its original input with `--historical-text` and `--historical-text-sha256` to render a fresh Nano recording and verify that the old job still downloads byte-for-byte afterward.

## Test Matrix

### A. Command Surface, Help, and Docs

| # | Command | Expected | Exit |
|---|---------|----------|------|
| A.1 | `tb version` | Shows version, commit, date, Go version | 0 |
| A.2 | `tb version --json` | Valid JSON with version, commit, date, go | 0 |
| A.3 | `tb --version` | Same version information | 0 |
| A.4 | `tb --help` | Includes completion, config, speak, status, version, voices | 0 |
| A.5 | `tb speak --help` | Includes --file, --voice, --speed, --output, --output-dir, --timeout, --raw, --no-download, --idempotency-key | 0 |
| A.6 | `tb status --help`, `tb voices --help`, `tb config --help`, `tb completion --help` | Each exits 0 | 0 |
| A.7 | `tb completion zsh` | Non-empty shell script output | 0 |
| A.8 | **Documentation check only**: compare README examples/output-mode claims against actual behavior for `--json`, `-o -`, and `--no-download --json`. Record mismatches as doc defects. | — | — |

### AUTH. Browserless Session Commands

The automated `AUTH_ONLY=1` subset uses a fresh HOME and does not contact Clerk or TTS Buddy. The authenticated cases below are development-only and require the local bridge plus the existing test account; never paste the email code or returned credential into a receipt.

| # | Command | Expected | Exit |
|---|---------|----------|------|
| AUTH.1 | `tb auth --help` | Lists `browser`, `email`, `login`, `status`, and `logout` | 0 |
| AUTH.2 | `tb auth status` with no stored session | Says `Not signed in`; no network request | 1 |
| AUTH.3 | `tb auth logout` with no stored session | Says `Already signed out`; no network request | 0 |
| AUTH.4 | `tb --json auth logout` with no stored session | Valid JSON with `success: true` and `status: signed_out` | 0 |
| AUTH.5 | `tb auth logout --local-only` with no stored session | Idempotent signed-out result; no network request | 0 |
| AUTH.5a | `tb auth email start --json` without `--email` | One JSON validation error, no prompt or network request | 2 |
| AUTH.5b | `printf '123456\n' \| tb auth email verify --challenge-id <opaque-id> --code-stdin --json` with no pending state | One JSON recovery error with `NO_PENDING_CHALLENGE`; no OTP echo | 1 |
| AUTH.5c | `tb doctor --json` in a fresh config directory | One readiness report with `ready: false`, auth `next_actions`, and no credential values | 1 |
| AUTH.6 | `tb auth login` against the reviewed development endpoints | Email-code login succeeds and stores one expiring `ttsc_` session without printing the code, Clerk proof, or credential | 0 |
| AUTH.6a | `tb auth email` against the reviewed development endpoints | Matches the `auth login` email-code compatibility behavior | 0 |
| AUTH.6b | `tb auth browser` against the reviewed development OAuth app and bridge | Opens Clerk, completes PKCE through the loopback callback, and stores one expiring `ttsc_` session without printing OAuth or CLI credentials | 0 |
| AUTH.6c | `tb auth email --signup` against the reviewed development endpoints with a fresh identity | Creates the Clerk user after one email-code verification, exchanges the active session, and stores one expiring `ttsc_` session; no code, Clerk proof, or credential is printed | 0 |
| AUTH.6d | `tb auth email start --email <approved-address> --signup --json` then `auth email verify` | Start returns `verification_required`, opaque ID, `requires_email_verification`, local expiry scope, and explicit handoff; verify reads six digits only from stdin and never prompts in JSON | 0/1 |
| AUTH.7 | `tb auth status` and `tb --json auth status` | Reports active/usable state and expiry; never returns the bearer credential | 0 |
| AUTH.8 | `tb speak "CLI session acceptance" --no-download` | Uses the CLI session when no permanent key override exists | 0 |
| AUTH.9 | `tb auth logout` then repeat it | First call confirms remote revocation and clears local state; second call is idempotent | 0 |
| AUTH.10 | `tb auth logout --local-only` with a stored development session | Clears only local state and warns that remote validity may remain until expiry | 0 |

Development bridge negative and concurrency cases (use the approved development identity; unknown-account input must be synthetic and must not create a user):

| # | Case | Expected |
|---|------|----------|
| AUTH.11 | Known account, correct fresh code | Login succeeds once |
| AUTH.12 | Unknown account | Same generic post-challenge message; no account enumeration and no credential |
| AUTH.13 | Incorrect code, then expired code | Generic failure; no proof or CLI credential |
| AUTH.14 | Account/session requiring MFA | Exchange rejects the proof; no credential |
| AUTH.15 | Clerk sign-in remains pending | No completed-session proof is accepted |
| AUTH.16 | Replay one completed Clerk proof | First exchange may succeed; every replay is rejected |
| AUTH.17 | Two concurrent exchanges for one proof | Exactly one succeeds |
| AUTH.18 | Two fresh logins | Second reports replacement only after saving; first CLI credential becomes unusable |
| AUTH.19 | Login → speak → status → logout → reuse | Speak/status work before logout; revoked credential is rejected afterward |
| AUTH.20 | Permanent key exists throughout login/logout | Stored `api_key` is byte-for-byte unchanged |

Signup-specific negatives:

| # | Case | Expected |
|---|------|----------|
| AUTH.21 | Existing email with `tb auth email --signup` | Always offers ordinary `auth email`; if the provider discloses an existing-email error at start or verification, the CLI gives the fixed login route; strict enumeration may instead show a generic verification prompt/notification, which is not proof of a new account; no automatic login attempt or second verification code |
| AUTH.22 | Signup requiring legal acceptance, CAPTCHA, MFA, or another missing field | Browser-auth fallback; no proof or CLI credential |
| AUTH.23 | Incorrect/expired signup code or failed backend exchange | Invalid code keeps the same pending challenge and rotated continuation token; expired/terminal failure clears it; no local credential write; temporary Clerk session is cleaned up; an already-created Clerk user is retained for later ordinary login |
| AUTH.24 | MFA, client-trust, new-password, or pending Clerk task | Structured error has `reason: BROWSER_AUTH_REQUIRED`, `human_action_required: true`, `retryable: false`, and `next_action: ttsbuddy auth browser`; no CLI credential or completed session is stored |
| AUTH.25 | Known account-not-found or existing-account conflict | Account-not-found recommends `auth email start --email <address> --signup --json`; existing-account conflict recommends structured login without `--signup`; unknown provider codes remain generic |

Development gate cases:

| Gate state | POST exchange | GET/DELETE and Agent TTS |
|------------|---------------|--------------------------|
| `CLI_AUTH_EXCHANGE_ENABLED` unset, `false`, or malformed | Fixed fail-closed 503; no Clerk/DB exchange work | Unaffected |
| Enabled with malformed `CLI_AUTH_CANARY_USER_IDS` | Fixed configuration 503 | Unaffected |
| Enabled with a valid allowlist containing the verified user | Exchange allowed after proof and entitlement checks | Unaffected |
| Enabled with a valid allowlist excluding the verified user | Generic rejection; no issuance | Unaffected |

After the first local write, inspect permissions without printing the config:

```bash
stat -f '%Lp %N' "$TB_HOME/.ttsbuddy" "$TB_HOME/.ttsbuddy/config.json"  # macOS: 700, 600
stat -c '%a %n' "$TB_HOME/.ttsbuddy" "$TB_HOME/.ttsbuddy/config.json"   # Linux: 700, 600
```

### B. Config and Precedence

| # | Command | Expected | Exit |
|---|---------|----------|------|
| B.1 | `tb config` | Resolved values shown; key redacted; speed shows `1.25`, not `1.2` | 0 |
| B.2 | `tb config --json` | Valid JSON; key redacted | 0 |
| B.3 | `tb config get key` | Redacted | 0 |
| B.4 | `tb config get voice` | `nano:af_heart` | 0 |
| B.5 | `tb config get speed` | `1.25` | 0 |
| B.6 | `tb config get timeout` | `30s` | 0 |
| B.7 | `tb config set voice st_m2` then `tb config get voice` | `st_m2`; reset to `nano:af_heart` | 0 |
| B.8 | `tb config set speed 0.9` then reset to `1.25` | Set and verified | 0 |
| B.9 | `tb config set speed 3.0` | Error: out of range | 2 |
| B.10 | `tb config set speed 1.0junk` | Error: invalid value | 2 |
| B.11 | `tb config set timeout garbage` | Error: invalid duration | 2 |
| B.12 | `tb config set bogus value` | Error: unknown key | 2 |
| B.13 | `tb config set key badformat` | Error: must start with `ttsb_` | 2 |
| B.14 | `tb config get nonexistent` | Error: unknown key | 2 |
| B.15 | `TTSBUDDY_VOICE=st_m2 tb config get voice` | `st_m2` (env overrides config) | 0 |
| B.16 | Fresh-home smoke: with a new empty HOME, `ttsbuddy version`, `ttsbuddy --help`, `ttsbuddy voices`, and `ttsbuddy completion zsh` should still work without config | All exit 0 | 0 |

### C. Voices

| # | Command | Expected | Exit |
|---|---------|----------|------|
| C.1 | `tb voices --offline` | Bundled table includes `st_m1` with 328 voice/language pairs and localized names, for example English `nano:af_heart` as `Heart` and French `st_m1` as `Louis`; no raw `F1`/`M1` labels | 0 |
| C.2 | `tb voices --offline --json` | Valid JSON array includes Supertonic language modes with native names and stable `st_*` IDs | 0 |
| C.3 | `tb voices --all` | Live deployed catalog with native display names. English lists ten styles before activation, 28 speakers after activation and zero while paused. | 0 |
| C.4 | `tb voices --all --json` | JSON from the live catalog, or a CATALOG_UNAVAILABLE error when the server is unreachable | 0 or 1 |
| C.5 | `tb voices --language fr --json`, `tb voices --engine supertonic --recommended --json` | JSON arrays remain stable; filters are additive and recommended returns one deterministic match | 0 |

### D. Non-POST Input Validation

| # | Command | Expected | Exit |
|---|---------|----------|------|
| D.1 | `tb speak` | Error: no input provided | 2 |
| D.2 | `tb speak --json -o - "test"` | Error: stdout mode conflict | 2 |
| D.3 | `tb speak -f /nonexistent` | Error: file not found | 2 |
| D.4 | `tb speak -f /tmp` | Error: not a regular file | 2 |

## POST Test Sequence

Every command below is a POST and must be separated by ~65 seconds. Reuse outputs instead of adding extra POSTs.

| # | Command | Expected | Exit |
|---|---------|----------|------|
| P.1 | `tb speak "File save smoke" -o "$TB_OUT/t1.mp3"` | Stderr includes "Saved to"; file exists and non-empty | 0 |
| P.2 | `tb speak "JSON smoke" --json > "$TB_OUT/t2.json"` | Valid JSON with status, job_id, audio_url. **Record job_id for status tests.** | 0 |
| P.3 | `tb speak "URL only" --no-download` | URL emitted; no file created. Note whether output is on stderr and record behavior. | 0 |
| P.4 | `tb speak "Quiet smoke" -o "$TB_OUT/t4.mp3" --quiet` | File exists; no human progress/status chatter | 0 |
| P.5 | `printf 'Piped text\n' \| tb speak - -o "$TB_OUT/t5.mp3"` | Stdin path works | 0 |
| P.6 | `tb speak -f "$TB_OUT/test.md" -o "$TB_OUT/t6.mp3"` | Markdown input path works | 0 |
| P.7 | `tb speak -f "$TB_OUT/test.md" --raw -o "$TB_OUT/t7.mp3"` | Raw markdown path works | 0 |
| P.8 | `tb speak "Stdout smoke" -o - > "$TB_OUT/t8.mp3"` | Stdout contains playable MP3 bytes; file non-empty | 0 |
| P.9 | `tb speak "Voice speed idem" -v st_m2 -l en -s 0.7 --idempotency-key manual-test-001 -o "$TB_OUT/t9.mp3"` | Custom voice, speed, and explicit idempotency key | 0 |
| P.10 | `tb speak "Auto-name smoke" --output-dir "$TB_OUT"` | Auto-named file created matching `ttsbuddy-YYYYMMDD-HHMMSS-<voice>.mp3` | 0 |

For an interrupted submission fixture, capture the JSON `error.idempotency_key`
and retry the identical text/options with `--idempotency-key <captured>`. The
fixture must return the original job rather than create a duplicate. If a
request already returned a job ID, resume with `tb status <job_id>` instead of
submitting again. Verify a body `retry_after_seconds` value wins over a valid
`Retry-After` header; a header-only delta and HTTP-date are accepted, while
malformed/negative values are ignored. A delay beyond the automatic retry bound
must return a structured retry instruction without retrying early.

**Optional POST regressions** (only if there is time/rate budget):
- `tb speak "bad key" -k ttsb_bad_key` → exit 1; human-readable auth error
- `tb speak "bad key" --json -k ttsb_bad_key` → exit 1; JSON error on stdout only

## Status and Output Verification

Use the job_id captured from test P.2:

| # | Command | Expected | Exit |
|---|---------|----------|------|
| S.1 | `tb status` | Uses saved last job | 0 |
| S.2 | `tb status --json` | Valid JSON | 0 |
| S.3 | `tb status <job_id>` | Shows specific job status | 0 |
| S.4 | `tb status <job_id> --watch --timeout 30s` | Exit 0 for completed job; no polling error | 0 |
| S.5 | `tb status 00000000-0000-0000-0000-000000000000` | Not found | 1 |

**Artifact verification:**
- `ls -lh "$TB_OUT"` shows expected output files
- `file "$TB_OUT/t1.mp3" "$TB_OUT/t8.mp3"` identifies audio/MP3 data
- Auto-named output exists inside `$TB_OUT`, not outside it
- No unexpected file is created for `--no-download`

## Assumptions and Release Gates

**Assumptions:**
- `AUTH_ONLY=1` is local and safe: it needs neither `TTSBUDDY_API_KEY` nor network access
- Tests run against production with a key subject to rate limiting
- Live voice catalog size is unstable; bundled offline inventory contains 328 choices
- `--json` is the authoritative machine-output mode; combined-mode behavior that contradicts README should be recorded

**Release gates:**
- Any exit-code mismatch is a **failure**
- Any documented command/flag missing from help is a **failure**
- Any README/help mismatch is a **doc failure**, even if binary behavior is acceptable
- Any POST test that requires a retry because of rate limit should be **rerun after waiting**, not marked failed

## Cleanup

```bash
tb auth logout || tb auth logout --local-only
rm -rf "$TB_HOME" "$TB_OUT"
unset TB_HOME TB_OUT TTSBUDDY_API_KEY
```

Confirm the temporary HOME and output directory are gone, the temporary CLI credential is revoked or expired, and the existing Clerk user and permanent key were not modified.
