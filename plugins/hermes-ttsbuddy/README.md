# TTS Buddy for Hermes Agent

This native Hermes provider invokes the installed TTS Buddy CLI for authentication, submission, polling, and MP3 downloads. The CLI sends synthesis text to the TTS Buddy API and uses the account's available usage quota; each synthesis is marked with the `agent` execution context. The plugin does not install software, log in, or purchase plans. Account deletion forwarding requires TTS Buddy CLI 0.16.0 or newer. The minimum Hermes version is 0.21.7.

## What changed in 0.2.3

Russian speech uses Алексей (`ru_m`, default) or Ирина (`ru_f`) at 0.8× to 1.5×.
If you saved a Russian style voice, choose one of these two voices before submitting.
Run `ttsbuddy voices --offline --language ru` on the Hermes host. If either voice
is missing, update the CLI and reopen the picker.

## What changed in 0.2.2

- Browse voices offline. Changing the profile language reuses the bundled catalog. Replacing the CLI reloads it on the next lookup.
- Select Norwegian speakers and see language-specific names for multilingual style IDs. Existing settings, voice preferences and credentials stay in place.
- Overlapping calls to the same MP3 destination on one provider instance stop before a second submission. Another destination is a separate request, even with identical text.
- Recovery checks the returned job ID before saving the MP3. If the service cannot confirm a job was saved, stop and contact support.

## Install

Use Hermes 0.21.7 or newer and the [latest TTS Buddy CLI](https://github.com/ngelik/ttsbuddy-cli/releases/latest) on the machine that runs Hermes. See the [installation guide](https://www.ttsbuddy.com/docs/developers/hermes-plugin). Once the Hermes catalog lists 0.2.3, install by name.

```bash
ttsbuddy --version
hermes plugins install ttsbuddy --enable
hermes plugins doctor ttsbuddy
```

For a catalog installation, use `hermes plugins update ttsbuddy` when the new entry appears. For a pinned install, run `hermes plugins install ngelik/ttsbuddy-cli/plugins/hermes-ttsbuddy --ref <full-40-character-commit-sha> --enable` with the reviewed SHA. Add `--force` to replace a previous installation after backing up any local plugin edits. Restart Hermes and run the doctor check again. An expired or revoked credential must be renewed separately.

The default plugin directory is `~/.hermes/plugins/ttsbuddy/` (or `$HERMES_HOME/plugins/ttsbuddy/`). With a remote Hermes backend, install the plugin and CLI on that remote host. Paths passed to the provider refer to files on the host executing Hermes.

## Configure

Set the global TTS provider and voice in the Hermes profile's `config.yaml`:

```yaml
tts:
  provider: ttsbuddy
  speed: 1.0
```

The plugin's ordinary per-profile settings live under `plugins.entries.ttsbuddy.settings`:

```yaml
plugins:
  entries:
    ttsbuddy:
      settings:
        cli_path: /usr/local/bin/ttsbuddy
        cli_config_dir: /home/hermes/.config/ttsbuddy
        language: en
        poll_timeout_seconds: 600
```

`cli_path` defaults to `ttsbuddy`. `cli_config_dir` is optional. Leave
`tts.voice` unset by default; to pin a voice, select an ID from the Hermes voice
picker. The picker reads the CLI's bundled offline catalog and filters it to
the plugin's supported voice IDs and language codes. It does not fetch the live
catalog, so its choices can differ from the versioned catalog used by the
installed CLI. Confirm the exact voice and language pair in the Hermes picker;
do not copy a CLI discovery result into `tts.voice` unless the picker also
offers that pair. `ttsbuddy voices` reports CLI choices, not Hermes picker
eligibility. `poll_timeout_seconds` must be between 30 and 1800.

English picker IDs use locale and voice names, such as `voice:en-us-heart` and
`voice:en-gb-emma`. Hermes preserves the spelling of older saved English IDs so
the CLI can verify them against the current catalog. Existing style IDs remain available outside Russian.
For Norwegian, set `language: "no"` in YAML
and select a Norwegian voice from the picker.

Choose one credential route for the active profile:

- **Profile secret:** set the plugin's masked `api_key` field in Hermes **Settings → Plugins**. Hermes stores it as the profile-scoped `TTSBUDDY_API_KEY`; the plugin passes it only to the TTS Buddy CLI process.
- **Existing CLI login:** set `cli_config_dir` to the absolute directory containing the CLI configuration you selected. The plugin passes that directory to the CLI and never opens credential files.

If both are configured, the profile secret takes precedence. The plugin resolves the current profile settings and secret for each call. It removes inherited `TTSBUDDY_*` variables from the CLI child environment so ambient endpoint, key, and config overrides cannot redirect the request.

## Requests and account allowance

The picker runs `ttsbuddy --json voices --offline`. Readiness uses local `doctor` checks. Neither validates credentials online. An empty picker can mean an old CLI or an incompatible language setting. Update the CLI or clear the filter to see all languages.

Each speech call runs one `speak` process with a fresh idempotency key. CLI 0.21.2 checks the live voice catalog before submission, polls only pending jobs, and downloads completed audio. New synthesis uses account allowance. Transport retries are handled by the CLI. A second speech call can create another billable job. Use recovery instead when a download fails or a link expires.

## Audio and recovery

The CLI downloads MP3. Hermes 0.21.7 can convert that artifact to Opus for voice-bubble platforms; the provider does not stream PCM. When another output format is requested, the saved file is still MP3 and uses an `.mp3` filename. TTS Buddy supports speed from `0.5` through `1.5`.

The provider stages and verifies the MP3, publishes it without replacing an existing MP3, and checks that the reported path and byte count match. Hermes 0.21.7 stages synthesis beside an existing requested output, so a failed synthesis preserves that existing file. On successful delivery, Hermes may still replace the requested path, and MP3-to-Opus conversion may write a same-stem `.ogg`. **Use the default timestamped output or provide a fresh, unique output path and stem on every call.**

The plugin launches the CLI as a subprocess and passes speech text through standard input. The CLI may read or update its own configuration and job state in the selected `cli_config_dir`; the plugin does not open CLI credential files. With the profile-secret route, Hermes supplies the API key to the CLI process. With the existing CLI login route, the CLI uses credentials from the selected CLI profile.

A local timeout or interruption stops the CLI process and removes partial local files; it does not cancel a hosted job. If Hermes reports a known job ID, use its `ttsbuddy_recover` tool with that exact ID and a new output path. Recovery uses the same profile credential route and invokes the CLI's download command for that existing job; it never submits speech. If the outcome is uncertain and no job ID is available, keep the returned idempotency key and do not retry with a different key.

Authentication, quota, rate-limit, and provider errors are returned without raw CLI output, credentials, or signed audio URLs. For account or CLI help, contact [support@ttsbuddy.com](mailto:support@ttsbuddy.com). For the CLI's existing authentication and setup guidance, see the [canonical TTS Buddy CLI skill](https://github.com/ngelik/ttsbuddy-cli/tree/main/skills/tts-buddy).

## Account deletion (TTS Buddy CLI 0.16.0+)

Account deletion is available only from the local Hermes terminal through the registered `hermes ttsbuddy` CLI command. The `/ttsbuddy-account` chat command provides guidance only; it never accepts deletion instructions or verification codes. Deletion requires fresh verification of an existing account and permanently removes cloud files, credentials, and identity, while cancelling subscriptions. Local downloaded audio remains.

All deletion stages require an existing, absolute `cli_config_dir` explicitly selected in the active Hermes profile. The same CLI config directory must be selected for `start`, `confirm`, `status`, and `cancel`, because the TTS Buddy CLI owns the protected continuation and recovery state there. The plugin does not open CLI credential or recovery files. A configured speech `api_key` does not authorize deletion and is never passed to these commands; account deletion uses the selected CLI profile even when the speech secret is also configured. The plugin checks for CLI 0.16.0 before running a deletion stage; older versions continue to support speech.

```bash
ACCOUNT_EMAIL="${ACCOUNT_EMAIL:?Set ACCOUNT_EMAIL to the existing account email}"
hermes ttsbuddy account delete start --email "$ACCOUNT_EMAIL"
# After start, set the challenge ID from its response.
CHALLENGE_ID="${CHALLENGE_ID:?Set CHALLENGE_ID to the returned challenge ID}"
hermes ttsbuddy account delete confirm --challenge-id "$CHALLENGE_ID" --confirm-email "$ACCOUNT_EMAIL" --yes
hermes ttsbuddy account delete status --challenge-id "$CHALLENGE_ID"
```

If abandoning before confirmation, cancel the challenge instead of running
`confirm`:

```bash
CHALLENGE_ID="${CHALLENGE_ID:?Set CHALLENGE_ID to the returned challenge ID}"
hermes ttsbuddy account delete cancel --challenge-id "$CHALLENGE_ID"
```

`confirm` requires both the exact prepared email and explicit `--yes`. In a terminal, the plugin prompts for the six-digit email code without echoing it; press Enter only when reusing proof already retained by the CLI. Alternatively, pass `--code-stdin` and provide at most eight bytes of protected input. The code is forwarded only through the child CLI's stdin and is never placed in arguments or receipts. `status` reads stdin only when its own `--code-stdin` flag is explicitly supplied; it delegates verification and GET-only status recovery to the CLI and never submits deletion. An empty code input lets the CLI decide whether verified proof is already retained.

`cancel` revokes an unused challenge and cannot undo a submitted deletion. Use `--apple-manual-fallback-confirmed` only if the service requires manual Sign in with Apple revocation and the account owner accepts that step. The wrapper makes one CLI call per stage and does not retry. It emits allowlisted JSON while preserving safe challenge, request, and correlation IDs, state, partial-cleanup indicators, and the CLI exit status; unknown or incomplete outcomes remain nonzero and should be checked with `status` using the same config directory.

## Deterministic tests

The tests use fake CLI processes and do not contact TTS Buddy. With a pinned Hermes checkout and its PM test interpreter, run:

```bash
make test-hermes-plugin \
  HERMES_SOURCE=/path/to/hermes-agent \
  HERMES_PYTHON=/path/to/hermes-test-env/bin/python
```
