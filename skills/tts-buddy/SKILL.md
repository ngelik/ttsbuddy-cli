---
name: tts-buddy
description: Text-to-speech for AI agents using the TTS Buddy CLI. Convert plain text, text or Markdown files, piped input (stdin), and public HTML webpages into saved MP3 audio. Use for voice and language selection, speech speed control, authorized sign-in or explicitly requested account deletion, asynchronous job tracking, and interrupted-job recovery without duplicate synthesis. Includes guidance for REST API and hosted MCP integrations.
---

# TTS Buddy — Text-to-Speech for AI Agents

Use TTS Buddy to turn notes, articles, Markdown documents, and public HTML
webpages into MP3 audio you can save and listen to. The CLI accepts plain text,
text or Markdown files, and piped input (stdin) for shell automation.

This skill guides CLI setup, authorized sign-in, voice and language selection,
speech speed settings, job tracking, and audio downloads. Recover interrupted
jobs using their existing job IDs or request identities to avoid duplicate
synthesis. It also explains when to use the REST API or hosted MCP integration.

Preserve the user’s language, content, output location, and authentication choices.
For ordinary audio tasks, finish with a saved MP3 file and verify the download.

## Start here: ordinary text or webpage audio

### Execution context declaration

When the caller chooses to declare a synthesis context, pass it on the `speak`
or `web` command with `--execution-context human|agent|automation`.
The equivalent environment variable is `TTSBUDDY_EXECUTION_CONTEXT`; a command
flag takes precedence. Omit it (or use `unknown`) when the caller cannot make a
reliable declaration. This value is analytics attribution only and does not
grant access or change billing.

An agent may declare its execution context on synthesis:

```bash
"$TTSBUDDY_BIN" speak "Text to narrate" --execution-context agent --output audio.mp3 --json
"$TTSBUDDY_BIN" web "https://example.com/article" --execution-context agent --output article.mp3 --json
```

If supplied, preserve the same context on retries of these submissions.

The declaration is validated before submission. Invalid values are rejected;
status and download commands never rewrite the context recorded on the original
job, and the value does not affect idempotency keys.

Complete the workflow from this skill and live CLI discovery. Routine installation,
network diagnosis, and argument handling should not need coordinator advice.
A platform approval, unavailable mailbox, CAPTCHA, MFA, legal acceptance, or a
purchase can still require the owner; this skill does not remove those boundaries.

Follow this short sequence; use the numbered reference sections below only as needed:

1. **Always use the latest stable published CLI.** At the start of every workflow,
   query the official GitHub latest-release metadata below; do not rely on a
   remembered version or cached package-manager metadata. Check
   `command -v ttsbuddy` and the installed version against that release tag.
   Reuse it if current; otherwise prefer installing or upgrading through
   Homebrew. Only if Homebrew cannot supply the latest stable release, use the
   official release ZIP/archive in a private directory as described below.
   Set `TTSBUDDY_BIN` to the selected absolute executable path and
   verify `--version` matches the selected release (ignoring a leading `v`).
   Run all subsequent commands through that exact path, including help. Pin it
   for the workflow; check for the latest release again on the next workflow.
2. **Save one execution context.** Create a private absolute config directory
   and an output directory. Record their paths and the executable path in a
   local nonsecret run note. Shell exports do not necessarily persist between
   tool calls: set `TTSBUDDY_BIN` and `TTSBUDDY_CONFIG_DIR` again in each process,
   or pass them in the subprocess environment. Remove only stale demo/endpoint
   overrides for this run. Preserve an intentionally supplied real credential.
3. **Run doctor and check connectivity.** Offline signed-out doctor exit 1 is
   expected. If public HTTPS requests fail to resolve hosts in a restricted
   shell, retry the same narrow request through the execution tool's permitted
   network/escalation mechanism, if available. Allow normal approval review;
   do not change DNS, OS settings, endpoint trust, or credentials. Generic
   `AUTH_ERROR` / `AUTH_FAILED` can hide a transport failure: verify public
   connectivity before changing signup to login or restarting authentication.
4. **Authenticate once.** Use an authorized existing credential, otherwise email
   start/verify. For an account known to exist use sign-in; use `--signup` only
   when creating an account is requested. If signup explicitly reports an
   existing account, continue with sign-in for the same address. A generic
   failure alone does not establish account existence. Discover authorized
   mailbox tools or a signed-in browser; read only the relevant verification
   message for the requested address. Do not assume clipboard access works
   across browser and shell. Use the stdin recipe below for code entry.
5. **Discover one voice.** Run the filtered catalog command in section 4. Avoid
   dumping the full live catalog unless the filtered result is insufficient.
6. **Save original inputs and one UUID per request.** Python `uuid.uuid4()` or
   `uuidgen` can create the UUID once. Save it with input, voice/language/speed,
   and output path before submission. Use separate keys for text and webpage.
7. **Generate with an explicit output path and JSON.** Use the section 6 commands.
   Retain the exit code and JSON. On failure, follow section 7 rather than
   blindly resubmitting. With a known job, use `download` to recover it.
8. **Verify and finish.** Check the file is nonempty and matches `download.bytes`.
   Logout an isolated session created by this run and confirm signed-out state.
   Report saved files, remaining limitations, and any owner intervention honestly.

### Discover and install the latest stable release

Query `https://api.github.com/repos/ngelik/ttsbuddy-cli/releases/latest` for the
latest published stable release, excluding drafts and prereleases. Reuse an
existing executable only when its version matches that release.

**Prefer Homebrew whenever available and supported on the host.** Check
`command -v brew`. If installation or upgrade is needed, refresh its metadata
with `brew update`, then run the applicable command:

```sh
# Not installed through Homebrew:
brew install ngelik/tap/ttsbuddy

# Already installed through Homebrew:
brew upgrade ngelik/tap/ttsbuddy
```

Upgrade only TTS Buddy, not all installed packages. Resolve the installed
executable's absolute path and verify its `--version` matches the live GitHub
release tag. Cached `brew info` alone does not establish that the tap is stale.
Do not install Homebrew itself solely for this workflow.

**Use the official release ZIP/archive only as a fallback:** Homebrew is absent,
unsupported, installation/upgrade fails after addressing execution-environment
issues, or refreshed Homebrew metadata still cannot provide the latest stable
release. Record why the fallback was necessary.

Select the latest release asset matching the host OS and architecture. Use the
returned `browser_download_url` values for the ZIP/archive and checksum asset;
do not guess tags or asset names. Download via HTTPS, verify its SHA-256 against
its exact filename entry in the published checksum file, inspect archive
entries, and extract into a new private directory. Record the tag, checksum,
absolute binary path, and `--version`. A checksum establishes consistency with
the published release, not independent publisher identity.

If public requests fail in the sandbox, apply step 3 to these public reads and
later authenticated CLI commands as needed. Never substitute a custom service
host or an older binary to get around connectivity restrictions. If the latest
release cannot be verified or neither installation method supports this host,
report the blocker instead of silently falling back to an older version.

### Shell and subprocess execution

Examples below assume the selected absolute `TTSBUDDY_BIN` and private
`TTSBUDDY_CONFIG_DIR` are set in **that invocation**. Prefer an argument array:

```python
import os, subprocess
run_env = os.environ.copy()
run_env["TTSBUDDY_CONFIG_DIR"] = config_dir  # retained absolute run path
result = subprocess.run(
    [cli_path, "voices", "--language", "en",
     "--recommended", "--json"],
    env=run_env, capture_output=True, text=True,
)
# Inspect result.returncode and parse result.stdout separately.
```

Do not turn a multiword command into one argument, join returned action argv
into shell text, or rely on zsh word splitting. Use `tts_exit` rather than the
read-only zsh variable `status`. For JSON receipts, keep exit status separately;
do not append shell status text to the JSON stream. Redact temporary audio URLs
when retaining or printing receipts for review.

## 1. Discover the service and choose an interface

Authoritative entry points:

- Agent capabilities: https://www.ttsbuddy.com/agentic
- Capability manifest: https://www.ttsbuddy.com/agentic.json
- Capability Markdown: https://www.ttsbuddy.com/agentic.md
- OpenAPI contract: https://www.ttsbuddy.com/agentic.openapi.json
- Agent quickstart: https://www.ttsbuddy.com/docs/developers/agent-quickstart
- CLI reference: https://www.ttsbuddy.com/docs/developers/cli
- Authentication: https://www.ttsbuddy.com/auth.md
- REST reference: https://www.ttsbuddy.com/docs/developers/api-reference
- API keys: https://www.ttsbuddy.com/docs/developers/api-keys
- Hosted MCP server card: https://www.ttsbuddy.com/.well-known/mcp/server-card.json
- Published CLI: https://github.com/ngelik/ttsbuddy-cli/releases

Documentation supports `Accept: text/markdown` where available.

Choose one interface:

| Interface | Use it for |
|---|---|
| CLI | Local text/Markdown files, stdin, public webpages, and downloaded MP3s |
| REST API | Application integration and direct HTTP job control |
| Hosted MCP | An MCP client with remote streamable-HTTP support |
| Website | Browser preview, account management, or required human authentication |

Hosted MCP is available at `https://mcp.ttsbuddy.com/mcp`. Inspect its current
server card and discover its live tools before using it. Do not build a wrapper
merely to access functionality already exposed by the hosted server.

The CLI, hosted MCP, and browser-local WebMCP are different interfaces.
The CLI itself is not an MCP server.

### Demo is not real synthesis

The CLI demo returns pregenerated audio for fixed sample inputs. A successful
demo proves that the demo path works; it does not prove arbitrary-text
synthesis or account authentication.

The website preview is a separate browser workflow.

For a user asking to narrate their own content, use real authenticated mode.
For the fixed recordings, follow the [CLI demo guide](https://www.ttsbuddy.com/cli).
Read the recorded voice ID from the sample’s status and use it with
`--language en --speed 1`. Pass the public demo credential, `ttsb_demo_cli`,
through the explicit `--key` flag on the demo endpoint.

## 2. Prepare the CLI and execution context

Always use the latest stable published `ttsbuddy-cli` release, discovered and
verified as described above. A fixed minimum version is not sufficient.

Check an existing installation before installing:

```sh
"$TTSBUDDY_BIN" --version
"$TTSBUDDY_BIN" --help
```

Follow the Homebrew-first installation procedure above. Use an official release
ZIP/archive only when Homebrew cannot provide the latest stable version on this
host. Official archives cover macOS/Linux, amd64/arm64; select an available asset
from release metadata. Windows is outside the verified release matrix described
by this skill.

### Isolate temporary agent sessions

For an independent agent run, use a private absolute config directory:

```sh
TTS_RUN_DIR="$(mktemp -d)"
chmod 700 "$TTS_RUN_DIR"
export TTSBUDDY_CONFIG_DIR="$TTS_RUN_DIR"
```

The exact directory assigned to `TTSBUDDY_CONFIG_DIR` must be mode `0700`.
If you create a nested `config` directory, apply `chmod 700` to that child too;
a private parent alone does not satisfy this requirement. For
`CONFIG_DIR_PERMISSIONS`, inspect the returned path/mode and apply the suggested
`chmod` only to your own run directory, then rerun doctor. Do not cancel a
challenge or delete a lock to fix directory permissions.

Keep this directory consistent across authentication, synthesis, status,
download, and logout. It isolates saved configuration, pending authentication,
session credentials, last-job state, and locks.

Use the user’s existing configuration instead if they specifically requested
it. Do not overwrite or delete another workflow’s configuration.

An isolated directory does not cancel environment overrides. Check whether
`TTSBUDDY_API_URL`, `TTSBUDDY_CLI_AUTH_URL`, or a demo credential was inherited.
Remove stale demo overrides from this run before real synthesis. Preserve a
real credential intentionally supplied by the user.

Run:

```sh
"$TTSBUDDY_BIN" doctor --json
```

A signed-out doctor report can legitimately exit nonzero. Read its findings
instead of treating every nonzero result as an installation failure.

After authentication:

```sh
"$TTSBUDDY_BIN" doctor --online --json
```

Online doctor verifies a stored CLI session or Auth.md agent token and its API
entitlement. With a permanent API key, it checks the key’s format locally and
contacts the public voice catalog. A healthy result in that mode establishes
connectivity. Doctor sends no verification email and generates no audio.

Do not enable a custom API host just to silence a connection error. A custom
credentialed endpoint must be explicitly trusted with the bearer credential.

### Configuration reference

Configuration normally lives in `~/.ttsbuddy/config.json`. Directory selection
is `--config-dir` > `TTSBUDDY_CONFIG_DIR` > the default; overrides must be absolute.
Use `config`, `config get <key>`, and `config set <key> <value>` to inspect or
change it. Credential output is redacted. For secrets, prefer a protected
environment over `config set key`, which places the value in process arguments.

| Purpose | Config key | Environment | Command flag |
|---|---|---|---|
| Credential | `key` / `api_key` | `TTSBUDDY_API_KEY` | `--key` |
| Voice (`speak`) | `voice` | `TTSBUDDY_VOICE` | `--voice` |
| Language (`speak`) | `language` / `default_language` | `TTSBUDDY_LANGUAGE` | `--language` |
| Speed (`speak`) | `speed` | `TTSBUDDY_SPEED` | `--speed` |
| Output directory | `output_dir` | `TTSBUDDY_OUTPUT_DIR` | `--output-dir` |
| Poll timeout | `timeout` | `TTSBUDDY_TIMEOUT` | `--timeout` |

Normal option precedence is flags > environment > config > defaults. Credential
precedence additionally includes stored CLI sessions, as described below.
Default output directory is the current directory; default polling timeout is
`10m`. Use Go durations such as `30s` or `2m`. `status --timeout` applies with
`--watch`; a timeout does not cancel the server job. `status` accepts an omitted
job ID to use saved last-job state; `download` requires an explicit ID. Prefer
explicit IDs for concurrent workflows.

Advanced endpoint settings are `api_url` / `TTSBUDDY_API_URL`, `cli_auth_url` /
`TTSBUDDY_CLI_AUTH_URL`, and `tts_api_base_url` / `TTSBUDDY_TTS_API_BASE_URL`.
`allow_custom_api_url` / `TTSBUDDY_ALLOW_CUSTOM_API_URL` opts into trusting a
custom host; never enable it merely to work around an error. Keep production
defaults unless the user specifically authorizes another endpoint.

## 3. Authenticate using the available authorized method

Prefer an existing authorized credential over creating another account or
session.

### Existing API key

Use the orchestrator’s secret mechanism to supply `TTSBUDDY_API_KEY`.
Do not place a real key in example commands, shared transcripts, source files,
or logs.

Create permanent API keys in Dashboard → Settings → API Keys. Subscription-backed
requests require API access and sufficient quota. The CLI checks the format of
keys supplied through the environment or config. Use `auth status --json` only
to inspect a stored CLI session.

### Auth.md agent access

An Auth.md agent access token uses the `ttsa_<8hex>_<48hex>` format.
Obtain the token through the Auth.md approval flow, then
pass it through `TTSBUDDY_API_KEY`, `--key`, or `ttsbuddy config set key`; the
CLI does not register agents or run a background refresh process. Credential
precedence remains `--key` > `TTSBUDDY_API_KEY` > an active stored `ttsc_` CLI
session > the persisted API key, so use `--key` or the environment for an agent
canary when a CLI session may also be stored. Tokens last up to one hour and
can be renewed using the identity assertion while the seven-day owner
authorization is active. Revoking an individual token still permits renewal.
After the authorization expires or the owner disconnects it, obtain fresh
owner approval before continuing. `ttsbuddy auth logout` revokes only a
stored `ttsc_` CLI session. Disconnect an agent authorization through Auth.md
or the account management operation documented there.

### Email authentication

Email and browser login store a separate expiring `ttsc_` CLI session, not a
permanent API key. Login/logout preserve the persisted `api_key`. Use
`auth status --json` to inspect session state; sessions have an absolute
seven-day lifetime. `auth logout` revokes the stored session; on remote failure
it retains local state. `auth logout --local-only` only removes local state.

Before starting, establish whether the agent has authorized access to the
mailbox or must hand off code entry to the owner. Reuse the same retained
executable/config paths for start and verify; do not switch configurations.

Existing account:

```sh
"$TTSBUDDY_BIN" auth email start --email "$EMAIL" --json
```

New account, only when account creation is requested:

```sh
"$TTSBUDDY_BIN" auth email start --email "$EMAIL" --signup --json
```

Read the returned challenge ID, expiry, and next action. A prepared challenge
is not a successful login.

Continue in the same config directory:

```sh
"$TTSBUDDY_BIN" auth email verify \
  --challenge-id "$CHALLENGE_ID" \
  --code-stdin \
  --json
```

Supply the verification code through protected stdin. Do not put it in shell
commands, process arguments, source files, screenshots, or reports. Prefer the
execution tool's protected-input mechanism. Do not echo or log the code.

For a runner that supports a PTY and private input, this Python recipe prompts
without terminal echo, then closes the CLI's stdin automatically. Set the three
nonsecret environment variables before launching it with a PTY:

```sh
python3 -c '
import getpass, os, subprocess
cli_path = os.environ["TTSBUDDY_BIN"]
run_env = os.environ.copy()
assert os.path.isabs(cli_path)
assert os.path.isabs(run_env["TTSBUDDY_CONFIG_DIR"])
code = getpass.getpass("Email verification code: ")
result = subprocess.run(
    [cli_path, "auth", "email", "verify", "--challenge-id",
     os.environ["CHALLENGE_ID"], "--code-stdin", "--json"],
    input=code + "\n", text=True, capture_output=True, env=run_env,
)
print(result.stdout, end="")
raise SystemExit(result.returncode)
'
```

Enter the code through protected terminal input; do not paste it into the Python
source. If the runner has an in-memory secret input instead, pass that value to
`subprocess.run(input=...)` with the same argv/environment; no PTY is needed.
If no protected input/mailbox mechanism exists, preserve the challenge and hand
off to the owner. Ask for the verification code through a protected input channel
and wait; do not search unrelated accounts or report the entire audio task as
finished. Resume verification after the code arrives using the same challenge
and config directory, unless the returned expiry error requires a new start.
Do not claim fully unattended completion in that case.

When `auth email start --json` returns
`next_step.status: "awaiting_verification_code"`, follow its structured action.
`next_step.action.argv` preserves the challenge and explicit config override;
`required_inputs` identifies the missing verification code, supplied through
stdin. If the authorized mailbox is unavailable, use the
`if_mailbox_unavailable` handoff to ask the owner and wait. `expires_at` with
`expiry_scope: "cli_continuation_deadline"` describes the local continuation,
not a guarantee about the provider code's lifetime. Use the structured
continuation rather than parsing the prose next action.

Direct CLI `--code-stdin` reads until EOF. If using it directly in a PTY, a newline
alone may leave it waiting: finish input with EOF (usually Ctrl-D on an empty
line), or use the recipe above. An `ENV=value reader | cli` pipeline applies ENV
only to the reader, not the CLI. Avoid clipboard pipelines; `NO_PENDING_CHALLENGE`
should first trigger a config-path check, not another email start.

Important behavior:

- Pending authentication has a local continuation deadline; the provider’s
  email code can expire sooner.
- Repeating `start` while a challenge is pending does not necessarily send
  another email.
- A wrong code may permit another verification attempt on the same challenge.
- An expired challenge requires following the returned restart guidance.
- Successful login replaces the previous CLI session, including one on another
  machine. Coordinate this if the account already has an active workflow.
- A generic `422` or provider rejection does not prove that an address is
  disposable.
- Do not cycle through disposable addresses to evade provider restrictions.

To abandon an attempt:

```sh
"$TTSBUDDY_BIN" auth email cancel --challenge-id "$CHALLENGE_ID" --json
```

### Human handoff

When `BROWSER_AUTH_REQUIRED` or `human_action_required: true` is returned,
stop repeating email verification. Follow the browser action or hand off the
required step:

```sh
"$TTSBUDDY_BIN" auth browser
```

Mailbox access, CAPTCHA, MFA, and legal acceptance may require human
participation. Report exactly what is needed and preserve resumable state.
This skill does not authorize bypassing those requirements.

A browser-control failure is not automatically an authentication failure.
Distinguish a tool-reported lock, timeout, unavailable tab, and actual login
rejection. Do not change operating-system security settings as part of a TTS
task.

### Permanently delete an account (v0.16.0+)

Use this workflow only when the user requests permanent deletion of the named
account. Ordinary synthesis cleanup uses `auth logout`; it does not authorize
account deletion. Deletion cancels subscriptions and removes cloud files,
credentials, and identity. Local audio downloads remain.

Deletion requires fresh existing-account email verification. Saved `ttsb_`,
`ttsc_`, and `ttsa_` credentials cannot authorize it; do not pass `--key`.
Keep the same private config directory throughout and read only the authorized
mailbox's new verification message. Never expose codes, JWTs, native tokens, or
raw continuation files in arguments, logs, or receipts.

```sh
"$TTSBUDDY_BIN" account delete start --email "$EMAIL" --json
# Pass the six-digit code securely on stdin, ending with EOF:
"$TTSBUDDY_BIN" account delete confirm --challenge-id "$CHALLENGE_ID" \
  --confirm-email "$EMAIL" --code-stdin --yes --json
"$TTSBUDDY_BIN" account delete status --challenge-id "$CHALLENGE_ID" --json
```

A new challenge returns `verification_required` and `deleted: false`; `start`
never creates an account. An active continuation resumes its saved state.
Use the returned challenge ID. `confirm` requires `--yes` and an exact match
for the prepared email before verification or DELETE. Reuse the secure stdin
code-entry method above with the deletion command's arguments.

To verify identity and inspect status without deleting, use
`account delete status --challenge-id "$CHALLENGE_ID" --code-stdin --json`
after `start`. It verifies the code and sends GET only. Only explicit `confirm`
may submit DELETE. `auth delete --json` is invalid and exits nonzero.

Preserve challenge, request, and correlation IDs in a nonsecret receipt. The CLI
saves a stable request UUID before DELETE and never automatically retries it.
Pending, partial, failed, and unknown outcomes exit nonzero; neither preparation
nor a failed subsequent login proves deletion. Recovery:

- Run `status` with the same config and challenge first. Explicitly rerun
  `confirm` with the same email and `--yes` only when a retry is authorized;
  a valid saved proof needs no new code and reuses the original request UUID.
- If proof expires, run `start` for the original email, then
  `status --code-stdin` for read-only recovery. The original owner and request
  UUID remain bound. If identity is already gone and completion cannot be
  verified, report the unresolved outcome and contact support@ttsbuddy.com
  with the saved request ID.
- Only a validated completed receipt reports `deleted: true`. Cached completion
  has `source: local_completed_receipt` and its verification timestamp.
  `local_receipt_saved: false` with a nonzero exit means the server completed
  deletion but local persistence failed: retain the server receipt and remove
  temporary authentication state from this private config directory.

Cancel an unused challenge with
`account delete cancel --challenge-id "$CHALLENGE_ID" --json`. It revokes
its temporary authentication; it cannot undo submitted deletion. Add
`--apple-manual-fallback-confirmed` only if the service requires it and the
user accepts manual Sign in with Apple revocation. Unrelated saved credentials
are preserved because their ownership is not recorded; do not erase another
workflow's profile. The production endpoint is pinned. Local fixtures alone
may use `TTSBUDDY_ACCOUNT_DELETION_URL` with the explicit
`TTSBUDDY_ALLOW_CUSTOM_API_URL=true` trust opt-in.

## 4. Discover a valid voice

Query the catalog instead of guessing IDs or speed ranges:

```sh
"$TTSBUDDY_BIN" voices --language en --recommended --json
```

Replace the language and optional engine filter with the user’s requirements.
Voice discovery and recommendations use the deployed catalog. Use `--offline` to inspect the bundled inventory when disconnected.

Inspect the returned voice’s:

- `id`
- `language` and `language_code`, when present
- `engine`, when present
- `min_speed`
- `max_speed`
- `recommended_speed`

Choose a matching returned voice and a speed within both its advertised range
and the CLI’s accepted range of 0.5× through 1.5×.
Missing metadata means unknown, not unsupported or unlimited. If filtering
returns no voices, broaden the filter or consult the catalog; do not invent
an ID.

To reuse a recommended voice and its speed in the commands below, capture the
filtered result once. This example uses `jq`. Continue only when both values
are present.

```sh
LANGUAGE=en
CHOICE="$("$TTSBUDDY_BIN" voices --language "$LANGUAGE" --recommended --json)"
VOICE_ID="$(printf '%s' "$CHOICE" | jq -er '.[0].id // empty')"
SPEED="$(printf '%s' "$CHOICE" | jq -er '.[0].recommended_speed // empty')"
: "${VOICE_ID:?No recommended voice was returned}"
: "${SPEED:?No recommended speed was returned}"
```

To select another language, change `LANGUAGE` and repeat discovery with the
same CLI binary. Use a base language such as `es` for all its speakers or
an exact locale such as `es-mx` for a regional choice. The online
`--recommended` result follows the current default for that target.
Keep the original target in `--language`. If a requested region or saved
speaker is unavailable, ask the user to choose again before submitting.

Set voice, language, and speed explicitly when reproducibility matters.
`speak` resolves flags, environment, local configuration, then built-in defaults
(the deployed English default, speed `1.2`). `web` sends voice, language, and speed only when
their flags are explicit; otherwise the backend uses account preferences.
Local voice/language/speed configuration and environment variables do not
override those omitted `web` options.

If a saved voice is unavailable, repeat discovery for the requested language
with the same CLI version. For REST requests, select a matching `code` and
`language_code` from the REST catalog. A CLI `id` can differ from a REST code.

### Narrate English and Russian account text (v0.26.0+)

`ttsbuddy capabilities --language ru --json` or `ttsbuddy capabilities --voice voice:en-us-heart --json` reads the public catalog. Check `.voices[].speech_controls` for the selected ID. Use `--delivery auto` for an expressive story, `--delivery poetry` or `--delivery dialogue` for an explicit style and ordinary speech for a neutral request. Preserve line breaks. For a manual reading omit delivery, set `--language en` or `--language ru` and choose an explicit voice. Use `--speech-edits edits.json` for a JSON array of readings, pauses or sentence pitch, or `--input-format ssml` for restricted markup. `--pitch` and `--pitch-range` control the whole recording. Use `--raw` for Markdown files with edits or SSML. Check `.meta.speech_controls` for preparation and `download.bytes` for the saved recording. Never resubmit to force an enhancement.

Only use controls the live catalog advertises. Keep one idempotency key per intended recording, including its delivery, ordered edits, input format and pitch. For example, when asked to narrate the Russian story in `story.txt`, choose a supported speaker first, then submit once.

```sh
"$TTSBUDDY_BIN" speak --language ru --voice "$VOICE_ID" --delivery auto \
  --file story.txt --idempotency-key "$REQUEST_KEY" --output "$OUTPUT_FILE" --json
```

Use the [speech reference](https://www.ttsbuddy.com/docs/developers/api-reference#speech-controls) for exact ranges, offsets and combinations. A prepared reading can contain no changes. Never send advanced controls to the demo, a webpage submission or a pass.

## 5. Prepare narration input

Supported CLI patterns:

```sh
# Plain text
"$TTSBUDDY_BIN" speak "Text to narrate"

# Text or Markdown file
"$TTSBUDDY_BIN" speak --file article.md

# Text supplied through stdin
"$TTSBUDDY_BIN" speak -

# Public HTML webpage
"$TTSBUDDY_BIN" web https://example.com/public-article
```

Use file input or protected stdin for private or lengthy content rather than
placing the narration in process arguments.

Markdown files ending in `.md` or `.markdown` receive deterministic narration
cleanup. It strips common formatting, image references, link URLs, and code
blocks delimited by triple backticks. Link labels and inline code text remain.

Use `--raw` if literal Markdown should be spoken. Inline text and stdin do not
receive that automatic Markdown-file preprocessing.

Do not assume binary PDF or DOCX files are valid `--file` input. Extract text
with an appropriate document tool first and verify the reading order.

`web` handles public HTTP(S) HTML, not authenticated pages, private network
addresses, or arbitrary downloadable document formats. It extracts content
locally and submits narration content and webpage metadata. It sends
`translate: "auto"`; the backend decides whether translation is
needed from the source and target language. There is no CLI translation toggle.

For files and stdin, the CLI reads at most 2 MiB plus 1 KiB before Markdown
cleanup. For webpages, it reads up to 6 MiB of HTML before extraction.
The CLI checks the trimmed text after preparation against a 500,000 UTF-16
code-unit limit. The standard subscription REST endpoint applies the same
limit to trimmed source text. Hosted synthesis accepts up to 100,000 Unicode code points of
prepared narration per recording. For example, a single 😀 counts as two UTF-16
code units and one Unicode code point. Split larger input at meaningful
boundaries, assign each chunk its own request identity, and preserve playback
order. Other interfaces have their own limits; consult their live documentation.

## 6. Generate and save real audio

Before submission, retain:

- The exact input or source file
- Voice, language, speed, and preprocessing choices
- A unique idempotency key for this logical request
- The intended output path

Generate the key once using the orchestrator’s UUID facility. Do not generate
a new key inside an automatic retry loop.

Create the output parent directory first.

```sh
# Send the selected voice ID and language together.
"$TTSBUDDY_BIN" speak --file "$INPUT_FILE" \
  --voice "$VOICE_ID" \
  --language "$LANGUAGE" \
  --speed "$SPEED" \
  --idempotency-key "$REQUEST_KEY" \
  --output "$OUTPUT_FILE" \
  --json
```

For a public webpage:

```sh
# Send the selected voice ID and language together.
"$TTSBUDDY_BIN" web "$PUBLIC_URL" \
  --voice "$VOICE_ID" \
  --language "$LANGUAGE" \
  --speed "$SPEED" \
  --idempotency-key "$REQUEST_KEY" \
  --output "$OUTPUT_FILE" \
  --json
```

Parse stdout as JSON and inspect the process exit status. Preserve structured
error output even when the process exits nonzero.

### Output semantics

| Command/mode | Result |
|---|---|
| `speak --output file.mp3 --json` | Saves audio and returns JSON with download details |
| `web --output file.mp3 --json` | Saves audio and returns JSON with download details |
| Bare `speak --json` or `web --json` | Returns metadata without saving audio, even with `--output-dir` |
| `speak` or `web` without JSON/output flags | Saves an automatically named MP3 in the resolved output directory |
| `--no-download` without JSON | Prints the temporary audio URL to stderr; saves no file |
| `status JOB_ID --json` | Inspects the job; does not download |
| `download JOB_ID --output file.mp3 --json` | Waits if needed, then saves existing job audio |
| `--output -` | Binary stdout workflow; keep separate from JSON |

For synthesis, status, download, machine-readable auth commands, account deletion, billing,
doctor, and voices, `--json` provides structured stdout; retain stderr
separately. Completion JSON uses
top-level `audio_url` and `job_id`, with metadata under `audio` and `stats`.
The CLI shows public voice IDs in `audio.voice` and `config get voice`.
It omits `audio.effective_engine`, `audio.native_voice` and `audio.model_revision`
while preserving job state and audio URLs.
Do not pipe `--no-download` stdout expecting a URL. `--json` with `--output -`
is rejected. Do not combine `--no-download` with an output path: `speak` rejects
it, while `web` skips saving. The config get/set and shell-completion commands
are not JSON APIs. Interactive `auth email` /
`auth login` reject `--json`; use email start/verify for automation.

After a successful saved result, `download.path` is the absolute destination
and `download.bytes` is the actual saved byte count.

Do not interpret a successful submission or a temporary URL as proof that a
local file exists.

## 7. Recover without duplicate synthesis

Once a job ID is known, prefer job recovery:

```sh
"$TTSBUDDY_BIN" status "$JOB_ID" --json

"$TTSBUDDY_BIN" download "$JOB_ID" \
  --output "$OUTPUT_FILE" \
  --json
```

`download` polls when necessary and never submits another synthesis request.
Use it after interrupted polling or file transfer. Current builds refresh a stale
download link only for the accepted job. Older builds can submit another job
on download failure. Use the explicit key and JSON workflow in section 6,
and recover a known job with `download` regardless of the CLI version.

For automatic recovery, read these fields when present:

- `error.code`
- `error.reason`
- `error.retryable`
- `error.retry_after_seconds`
- `error.next_action`
- `error.idempotency_key`
- `error.action`

`error.action` can contain `type`, `argv`, `required_inputs`, and `url`.
Common action types include `authenticate`, `browser_authentication`,
`verify_code`, `retry_submission`, `status`, `download`, `account`, and
`input_correction`.

Execute a suitable `action.argv` as a process argument array, never by joining
it into a shell command or passing it to `eval`. Check that it matches the
current task and supply any required inputs through the appropriate channel.

An action describes the next step; it does not grant permission for purchases,
account changes, or other new external actions.

### Recovery decisions

| Condition | Next step |
|---|---|
| Job ID known; polling or transfer interrupted | Inspect or download that same job |
| Submission outcome ambiguous; no job ID | The CLI already performs up to three internal retries for network failures and HTTP 429/500/502. Do not add another retry based only on `retryable`; follow an explicit recovery action for a permitted transport retry. For an `INTERNAL_ERROR` or explicit stop instruction, contact support if no job ID is available. |
| Original stdin no longer available | Recover the input before retrying; do not invent replacement text |
| Session expired or revoked | Reauthenticate; then recover the known job |
| Invalid email code | Follow retry guidance for the same challenge |
| Browser/human verification required | Hand off; stop email retries |
| Rate limited | Wait for returned retry timing, then retry the appropriate operation |
| Quota exhausted or subscription inactive | Report the required account action; do not loop synthesis |
| Invalid input or excessive length | Correct input before submitting |
| Definitively failed or expired job | Follow fresh-submission guidance; a new key may be required |
| Unknown or unchanged failure | Stop after bounded attempts and report evidence |

Reuse an idempotency key only for the identical logical request. Changing text,
voice, language, speed, or webpage content changes the request.

The `web` command fetches and extracts the page on every invocation; it has no
option to replay saved extracted content. Its internal transport retries reuse
the same request body, but rerunning the command can change that body. Recover
a known job with `download`. If no job is known and unchanged content cannot be
established, stop rather than reuse the original key with a newly fetched page.
For workflows that need reproducible content retries, save extracted text first
and submit it with `speak --file`.

Respect returned retry timing. The CLI performs up to three internal retries
for network failures and HTTP 429/500/502, with bounded backoff; delays beyond
its 30-second automatic limit are returned to the caller, and explicit server
guidance can rotate an idempotency key. Retain the effective key from recovery
output. These built-in attempts do not make an additional wrapper retry safe:
follow explicit recovery actions for permitted transport retries, and do not
resubmit based only on `retryable`. An `INTERNAL_ERROR` or explicit stop
instruction can leave the outcome unknown; if no job ID is available, stop and
contact support with any request ID provided. Do not automatically retry
authentication, quota, validation, or human-handoff failures as transient
network errors.

Exit codes are `0` for command success, `1` for runtime/API failures, `2` for
usage/input errors, and `130` for handled interruption. Read the payload too:
`status` can succeed while a job is still processing, and `billing status` can
succeed while an operation is pending. Preserve recovery information and any
known job ID rather than starting over.

## 8. Interpret metadata honestly

Completion metadata distinguishes reported or estimated values from actual
local observations:

| Field | Meaning |
|---|---|
| `audio.duration_source = provider` | Provider-reported duration, not independent measurement |
| `audio.duration_source = estimated` | Estimated duration |
| `audio.duration_source = unknown` | Provenance is unavailable |
| `audio.file_size_source = content_length` | Size observed from successful HTTP headers |
| `audio.file_size_source = estimated` | Estimated size |
| `audio.file_size_source = unknown` | Provenance is unavailable |
| `download.bytes` | Actual bytes saved locally |
| Missing `expires_at` | Expiry is unknown |

Metadata is returned by the service and may be absent on older jobs. The CLI
preserves its provenance fields; do not relabel estimates as measured facts.

Download temporary audio promptly. A job’s existence does not guarantee its
audio remains available indefinitely.

If accurate duration or media validation is required, inspect the downloaded
file with an available media tool such as ffprobe/ffmpeg. That is an optional
verification step, not a runtime dependency for ordinary CLI use.

## 9. REST alternative

Use the REST API when direct HTTP integration is more appropriate.

Read `speech_controls` on the matching REST voice row. For direct English and Russian account text, select an advertised `delivery` mode for expressive narration. Omit delivery for manual edits or ordinary speech. Check `meta.speech_controls` for accepted settings. Use the original key and payload to recover an uncertain submission.

```text
POST https://www.ttsbuddy.com/v1/agent-tts
GET  https://www.ttsbuddy.com/v1/agent-tts?id=JOB_ID
```

Submission headers:

```text
Authorization: Bearer <authorized credential>
Content-Type: application/json
Idempotency-Key: <stable key for this logical request>
```

Read the [public V1 voice catalog](https://www.ttsbuddy.com/api/v1/voices)
without credentials. Online CLI discovery uses the same data. Select a
`.voices[]` row by `.language_code` for a base target or `.locale_code` for an
exact region. Send its `.code` as `voice` together with that target as
`language`. Shared codes can occur in more than one language. CLI `id` values
can differ from REST codes. Omit `speed` unless the value is supported.

To follow the default for new text, send the target as `language` and omit
`voice`. To pin the current default, read `language_defaults` for a base
language or `locale_defaults` for a regional target, then match the returned
code and target in the same snapshot. If no row matches, stop and refresh
discovery. Preserve already accepted requests for retries.

After selecting one REST catalog row, set these variables from that same row:

```sh
REST_VOICE_CODE="${REST_VOICE_CODE:?Set from the selected row .code}"
REST_LANGUAGE_CODE="${REST_LANGUAGE_CODE:?Use the same row .language_code or exact .locale_code}"
jq -n --arg text "Original text to narrate" --arg voice "$REST_VOICE_CODE" \
  --arg language "$REST_LANGUAGE_CODE" \
  '{text: $text, voice: $voice, language: $language}'
```

Subscription credentials support direct text and webpage requests. A prepaid
access pass supports direct text only, up to 100,000 UTF-16 code units per
request and the pass’s remaining allowance.

A `200` completion can include `audio_url`; a `202` means processing continues.
Poll the returned job ID until terminal state. Respect polling/rate-limit
guidance and download on completion.

Use the documented query parameter `id`; do not invent a
`/agent-tts/JOB_ID` route.

For direct downloads, treat returned URLs as temporary data. Do not forward
the API bearer credential to a storage host or blindly follow redirects into
private network destinations. Prefer the CLI’s existing downloader when it
fits the task.

## 10. Owner-approved billing recovery

Production purchases are available with a separate owner grant for the exact
monthly upgrade and completed payment setup. Use read-only `billing plans` and `billing status`
for discovery, obtain a quote, and explicitly execute `billing upgrade` only
within that grant. If the server returns `AGENT_BILLING_NOT_ENABLED`, stop;
owner approval does not bypass a disabled execution gate.

A `ttsa_` credential identifies the agent; login approval alone is not spending
permission. Billing requires a separate owner grant for one exact upgrade in
the TTS Buddy Agent Billing page. `speak`, login, and ordinary command retries
never purchase implicitly. An agent quota error suggests read-only billing
status. With the owner's existing authorization for that exact upgrade, the
agent may explicitly orchestrate this sequence:

```sh
"$TTSBUDDY_BIN" billing plans --json
"$TTSBUDDY_BIN" billing status --json
"$TTSBUDDY_BIN" billing quote --plan pro --json
"$TTSBUDDY_BIN" billing upgrade --quote "$OPERATION_ID" --json
"$TTSBUDDY_BIN" billing status --operation "$OPERATION_ID" --json
```

Set `OPERATION_ID` to the returned quote’s `operation_id`; placeholders are not
literal command arguments. Plans are monthly `pro` or `ultimate`; actual
eligibility is determined by the server. `quote` creates a server-side operation
without charging. Inspect its `quote` amounts (minor currency units), currency,
recurring interval, tax, estimate flag, and expiration before execution.

After the operation reports both `state: "succeeded"` and
`entitlement_ready: true`, retry the original TTS request once with identical
input, voice, language, speed, and idempotency key. Retain the original input,
including stdin. For `web`, apply the retained-content limitation in section 7;
do not claim an identical retry after fetching changed content. Stop if quota
is still exhausted. Historical success without current
entitlement does not authorize resuming synthesis. If the grant is absent,
payment action is required, or manual review is requested, follow the human
handoff instead of executing another purchase or looping synthesis.

The owner reviews the exact recurring Stripe Price, currency, tax treatment,
renewal terms, and payment method. Setup can collect a billing address and
payment method without purchasing. The server verifies the current grant,
automatic-tax invoice preview, owned customer and invoice, then reads back the
subscription before entitlement changes. A decline, payment-authentication
step, or uncertain network response is a recovery state: do not blindly replay
the command. Taxes and the immediate invoice total are provider-calculated and
may differ from the recurring base price.

## 11. Finish and report

For a requested local MP3:

1. Confirm completion.
2. Confirm the destination exists and is nonempty.
3. Confirm the saved size matches `download.bytes` when returned.
4. Provide the local artifact or requested output location.
5. Retain the job ID when useful for subsequent recovery.

For an isolated temporary CLI session created for this task:

```sh
"$TTSBUDDY_BIN" auth logout --json
```

Verify logout before deleting temporary authentication files. Removing local
configuration alone does not revoke the remote session. Do not log out or
revoke credentials belonging to another active workflow.

Keep the final response brief:

- What was generated
- Where the audio was saved
- Voice/language if useful
- Whether duration is estimated or measured, if mentioned
- Any unresolved limitation or required human step

Do not claim successful authentication from challenge creation, real synthesis
from a canned demo, a successful download from metadata alone, or completion
of a test that was blocked by unavailable browser or mailbox access.
