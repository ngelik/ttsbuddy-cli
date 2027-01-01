# TTSBuddy CLI — text to speech from your terminal

Convert text, Markdown files, and webpages to MP3 with the [TTS Buddy](https://www.ttsbuddy.com) API. Use it interactively, in shell scripts, or with AI agents.

- Discover currently available voices for each supported language in the live catalog.
- Read inline text, files, or stdin; extract readable articles from webpages.
- Save audio locally, return JSON, and recover existing jobs without submitting them again.
- Sign in through a browser or email, or use credentials for automation.

This guide describes the [latest release](https://github.com/ngelik/ttsbuddy-cli/releases/latest). Audio generation uses the hosted TTS Buddy service and your account's plan allowance.

[CLI documentation](https://www.ttsbuddy.com/docs/developers/cli) · [Agent skill](skills/tts-buddy/SKILL.md) · [Try the demo](https://www.ttsbuddy.com/cli)

## Install and update

**Homebrew (macOS)**

```bash
brew install ngelik/tap/ttsbuddy
# Update an existing installation:
brew upgrade ngelik/tap/ttsbuddy
```

**Binaries** — download the [latest release](https://github.com/ngelik/ttsbuddy-cli/releases/latest) for macOS or Linux (Apple Silicon/ARM64 or x86-64), then put `ttsbuddy` on your `PATH`. Releases include checksums, signed checksum bundles, SBOMs, and GitHub provenance attestations.

**Go source install** — install the current tagged version with Go, or pin the version used by your project.

```bash
go install github.com/ngelik/ttsbuddy-cli/cmd/ttsbuddy@latest
```

For a reproducible install, replace `@latest` with a release tag such as `@v0.21.0`. The CLI reads the module version from Go build information. Add your `GOBIN` directory (by default, `$(go env GOPATH)/bin`) to `PATH` if needed.

Check the version and which installation your shell uses:

```bash
ttsbuddy version
type -a ttsbuddy
ttsbuddy voices --language en --recommended --json
```

The `voices` command is a live-catalog smoke check: it should return one English voice record and does not submit synthesis or use plan quota. If it returns `CATALOG_UNAVAILABLE`, check network access and confirm that your shell is using the intended version.

## Quick start

```bash
ttsbuddy auth browser
ttsbuddy speak "Hello from TTS Buddy" --output hello.mp3
```

Open `hello.mp3` in your audio player. Browser authentication supports sign-in and signup. For terminal email authentication, use `ttsbuddy auth email`, or `ttsbuddy auth email --signup` for a new account. Browser-only requirements such as MFA or CAPTCHA require the hosted flow.

For unattended scripts, create a permanent API key in [Dashboard → Settings](https://www.ttsbuddy.com/dashboard) and supply it through `TTSBUDDY_API_KEY` using your secret manager. See the [API Keys guide](https://www.ttsbuddy.com/docs/developers/api-keys).

Want to try the workflow first? The [no-signup demo](https://www.ttsbuddy.com/cli) uses fixed samples and pregenerated audio. Its [local script](demo/README.md) is included in this repository.

## Examples

```bash
# Narrate a Markdown file (formatting is cleaned up automatically)
ttsbuddy speak --file article.md --output article.mp3

# Read from a pipe
cat notes.txt | ttsbuddy speak - --output notes.mp3

# Find a French voice, then narrate French text
FRENCH_VOICE_ID="$(ttsbuddy voices --language fr --recommended --json | jq -er '.[0].id // empty')"
: "${FRENCH_VOICE_ID:?No recommended French voice was returned}"
ttsbuddy speak "Bonjour" --voice "$FRENCH_VOICE_ID" --language fr --speed 0.9 --output bonjour.mp3

# Discover a current English voice ID, then narrate with it
VOICE_ID="$(ttsbuddy voices --language en --recommended --json | jq -er '.[0].id // empty')"
: "${VOICE_ID:?No recommended English voice was returned}"
ttsbuddy speak "Hello" --voice "$VOICE_ID" --language en --output hello-en.mp3

# Narrate a webpage using your account's voice, language, and speed preferences
ttsbuddy web https://www.ttsbuddy.com/docs/ --output guide.mp3

# Save audio and return the response plus local file metadata as JSON
ttsbuddy speak "Build complete" --output result.mp3 --json

# Check or download an existing job without generating new audio
JOB_ID="${JOB_ID:?Set JOB_ID to the returned job ID}"
ttsbuddy status "$JOB_ID" --watch --json
ttsbuddy download "$JOB_ID" --output recovered.mp3 --json
```

## English and Russian speech controls (v0.26.0+)

Discover what a voice supports before using account minutes. These public lookups need no credentials.

```bash
ttsbuddy capabilities --language ru --json
ttsbuddy capabilities --voice voice:en-us-heart --json
ttsbuddy voices --language en --json
```

Use the selected row’s `speech_controls` with direct account text only. A missing field leaves support unconfirmed. Use `--delivery auto` for expressive narration, `poetry` for verse, `dialogue` for a conversation read by one voice, or `plain` for a neutral reading. Omitting all controls preserves ordinary speech. Each example below creates a separate recording.

```bash
ttsbuddy speak --file story.txt --language ru --voice ru_f --delivery auto --output story.mp3 --json
ttsbuddy speak "Is everything ready?" --language en --voice voice:en-us-heart --pitch 1 --pitch-range 1.1 --output question.mp3 --json
```

For manual changes, omit `--delivery`. Pick an explicit English voice. Pass a JSON array file with `--speech-edits edits.json` for pronunciation, pauses or whole-sentence pitch. For example, `[{"type":"pause","at":4,"duration_ms":400}]` pauses after the comma in `One, two.` Count Unicode code points in the exact input from zero, including whitespace. Alternatively use `--input-format ssml` for restricted speech markup. For either input, pass `--raw` on Markdown files to preserve offsets and markup. Recording pitch uses semitones with `--pitch` and a multiplier with `--pitch-range`. See the [speech reference](https://www.ttsbuddy.com/docs/developers/api-reference#speech-controls) for language limits.

Check `meta.speech_controls` for what was prepared. Automatic delivery can leave ordinary prose unchanged. Use `--output` with `--json` to save audio, then verify `download.bytes`. For recovery retain the same key and exact input and options, or use `download` when the job ID is known. Never resubmit to force an effect.

## Voice IDs and JSON output

Use `ttsbuddy voices` from the same installed CLI that will submit the request.
Pass the voice ID and language from one row. If no voice is returned, check
the live catalog with `--all`. The `--offline` inventory cannot confirm availability.
Use `--language` with `--recommended` for the deployed language or locale default.
The server verifies availability before reserving usage. For ordinary `speak`
requests with explicit `--voice`, base `--language` and `--speed`, the CLI can
skip a separate catalog request for known exact pairs. The direct speed range
is 0.7 to 1.5 for named English and multilingual speakers and 0.8 to 1.5 for
Russian and shared style IDs. The CLI sends the same Nano code for each known
English ID as discovery does. Saved choices, speech controls, regional tags,
unrecognized pairs and custom endpoints still use discovery. Set `TTSBUDDY_FORCE_DISCOVERY=1` to restore
the catalog check for every hosted selection. If a voice was removed, choose
another ID explicitly. Offline rows never authorize hosted work.

For fresh hosted text recordings the CLI can negotiate a first delay and one
earlier status check with the service. A miss restores ordinary backoff and
respects any longer cooldown. Set `TTSBUDDY_DISABLE_ADAPTIVE_V3=1` to use the
previous polling protocol. Recovery and `status --watch` retain their own
schedules.

Online discovery reads the [public V1 catalog](https://www.ttsbuddy.com/api/v1/voices)
without credentials. To browse all Spanish speakers, use `ttsbuddy voices --language es`.
For the current Mexican Spanish default, use
`ttsbuddy voices --language es-mx --recommended --json`.
Use that same region with `--language` when submitting your selected speaker.

For REST, send the matching row’s `code` as `voice` together with its
`language_code` or exact `locale_code` as `language`. Some CLI IDs differ from
REST codes. To follow the service default, send the target language or region
without `voice`. Look up the current choice in `language_defaults` for a base
language or `locale_defaults` for a region.

Upgrade from 0.24.0 or earlier to keep using online discovery after V2 retires.
Use `brew upgrade ngelik/tap/ttsbuddy`, replace the binary, or rerun the Go
install command above. Each online `voices` invocation checks the current catalog.
For example, `ttsbuddy voices --language ru --recommended --json` shows the
current Russian default and its supported speeds. Use `ttsbuddy voices --language ru`
to choose a replacement for a retired Russian style, then run
`ttsbuddy config set voice <id>`. This preserves your saved speed, so check
that the new voice supports it. Past recordings remain playable.

For `speak` and `web`, `--json` prints job details without downloading audio.
Add `--output file.mp3` to save the file too. The CLI displays public voice IDs
in `audio.voice` and `config get voice` and omits `audio.effective_engine`,
`audio.native_voice` and `audio.model_revision`. You can still use the job ID
with `status` and `download` to recover an existing recording.

Set `api_url` or `TTSBUDDY_API_URL` to the API endpoint without a job ID or
fragment. Pass the job ID to `status` or `download` separately. If a redirect
changes the job ID or a status response omits it or returns a different ID,
the CLI stops with `INVALID_RESPONSE` and leaves the destination unchanged.
Check the endpoint before resuming with the original job ID.

`speak` uses CLI configuration. `web` uses account preferences for each of
`--voice`, `--language` and `--speed` that you omit.

## Commands

| Command | Purpose |
| --- | --- |
| `speak` | Convert text, a file, or stdin to speech |
| `capabilities` | Check speech controls for a language or voice |
| `web URL` | Extract and narrate a readable webpage |
| `voices` | Browse deployed voices, or use `--offline` for the bundled inventory |
| `status [job_id]` | Inspect a job; omit the ID to use the last local job |
| `download JOB_ID` | Save audio from an existing job, polling if needed |
| `auth` | Sign in, inspect the stored CLI session, or log out |
| `account delete` | Prepare, confirm, inspect or cancel permanent account deletion |
| `billing` | Inspect agent billing and explicitly execute an authorized upgrade |
| `config` | View or set local configuration |
| `doctor` | Check local readiness; `--online` adds connectivity checks |
| `completion` | Generate shell completions |
| `version` | Show the installed version |

Run `ttsbuddy speak --help`, `ttsbuddy voices --help`, or another command's `--help` flag for usage. Use `--json` for structured output. Configuration defaults to `~/.ttsbuddy`; `--config-dir` or `TTSBUDDY_CONFIG_DIR` selects an isolated directory.

## AI agents and billing

Use the [TTS Buddy agent skill](skills/tts-buddy/SKILL.md) for authentication, voice selection, JSON contracts, safe retries, configuration, and billing recovery. Copy `skills/tts-buddy/` into your agent's skills directory, or give the agent the file directly.

For Hermes Agent, see the [native TTS Buddy plugin guide](plugins/hermes-ttsbuddy/README.md) for installation, profile setup, audio delivery, and job recovery.

Find the text-to-speech skill in these directories:

- [skills.sh](https://www.skills.sh/ngelik/ttsbuddy-cli/tts-buddy)
- [SkillMD.ai](https://skillmd.ai/skills/tts-buddy-text-to-speech-agent-skill/)

Agent access is issued through the owner-approved [Auth.md flow](https://www.ttsbuddy.com/auth.md). The CLI accepts those credentials but does not register or renew them. Structured email authentication is also available for authorized mailbox workflows; see the skill for the start/verify protocol.

While a job is processing, the CLI backs off between status requests, even when the server returns a zero delay. Longer server waits take precedence. If a download fails, recover with `ttsbuddy download JOB_ID`. The CLI can refresh a stale link for the same job without starting a second generation.

In source builds with the explicit-key retry fix, `speak` and `web` stop with `NEW_REQUEST_REQUIRED` if the service asks them to replace a supplied `--idempotency-key`. Check the previous attempt before starting a new billable request. A zero-second submission retry hint uses bounded backoff. If access is rejected while polling, renew access and recover the accepted job using `error.details.job_id`. The packaged CLI v0.21.2 predates these changes.

For CLI builds containing the job-persistence fix, a `JOB_PERSISTENCE_FAILED` response stops automatic retries and key rotation. Do not submit it again with the same or a fresh idempotency key; contact [support@ttsbuddy.com](mailto:support@ttsbuddy.com) with the validated `request_id` shown in the error when available.

**Login approval is not spending permission.** Production agent purchases require a separate owner grant for the exact monthly upgrade, completed payment setup, a current quote, and an explicit `billing upgrade` command. Exhausted quota, login, and synthesis retries never purchase a plan automatically. Follow the skill's billing procedure before any purchase or synthesis retry.

## Permanently delete an account

Available from **v0.16.0**. Deletion cancels subscriptions and permanently removes
cloud files, credentials, and identity. Local downloads remain. `auth logout`
only signs out a CLI session; `auth delete` is not a command.

```bash
ACCOUNT_EMAIL="${ACCOUNT_EMAIL:?Set ACCOUNT_EMAIL to the existing account email}"
ttsbuddy account delete start --email "$ACCOUNT_EMAIL" --json
# Securely supply the fresh six-digit email code through stdin, followed by EOF.
CHALLENGE_ID="${CHALLENGE_ID:?Set CHALLENGE_ID to the ID returned by start}"
ttsbuddy account delete confirm --challenge-id "$CHALLENGE_ID" \
  --confirm-email "$ACCOUNT_EMAIL" --code-stdin --yes --json
ttsbuddy account delete status --challenge-id "$CHALLENGE_ID" --json
```

Before confirming, abandon an unused challenge with:

```bash
CHALLENGE_ID="${CHALLENGE_ID:?Set CHALLENGE_ID to the returned challenge ID}"
ttsbuddy account delete cancel --challenge-id "$CHALLENGE_ID" --json
```

Fresh email verification, the exact prepared email, and `--yes` are required;
saved speech or agent credentials do not authorize deletion. Keep codes out of
arguments and logs. Use the same private config directory throughout.

Preparation reports `deleted: false`; only verified completion reports
`deleted: true`. Pending or unknown outcomes are not success. Preserve the
challenge and request IDs; use `status` before any explicit retry. For read-only
email verification, use `status --code-stdin`: it sends GET only.
See the [skill's deletion contract](skills/tts-buddy/SKILL.md#permanently-delete-an-account-v0160)
for recovery, receipt handling, and cancellation limits.

## Help and development

- [CLI guide](https://www.ttsbuddy.com/docs/developers/cli) and [API reference](https://www.ttsbuddy.com/docs/developers/api-reference)
- [Agent skill and technical reference](skills/tts-buddy/SKILL.md)
- [Report a bug](https://github.com/ngelik/ttsbuddy-cli/issues) or email [support@ttsbuddy.com](mailto:support@ttsbuddy.com)
- [Contributing](CONTRIBUTING.md) · [Security reporting](SECURITY.md)

Build and check the source:

```bash
make build
make test
make lint
make vuln
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and contribution guidance, and [AGENTS.md](AGENTS.md) for release checks.

## License

[MIT](LICENSE)
