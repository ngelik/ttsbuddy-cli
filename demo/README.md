# TTSBuddy CLI Demo

This demo is for the TTSBuddy CLI demo page at https://www.ttsbuddy.com/cli.

It uses a constrained no-signup endpoint:

```bash
export TTSBUDDY_API_URL=https://www.ttsbuddy.com/v1/cli-demo
```

The released CLI validates `TTSBUDDY_API_KEY` as a normal subscription
credential. The constrained demo credential is intentionally short, so pass it
explicitly on each command:

```bash
DEMO_API_KEY=ttsb_demo_cli
```

Demo mode accepts only these sample files plus the public CLI docs URL. It returns pregenerated MP3s so people can try the CLI without signup and without exposing a public arbitrary TTS generator.

`demo/cli-demo.sh` runs in constrained demo mode by default. It ignores inherited `TTSBUDDY_API_KEY` and `TTSBUDDY_API_URL`, uses the demo endpoint/key, and prints only a redacted key.

For manual commands, read the voice ID from the recorded sample so requests stay
aligned with its pregenerated audio. These commands use `jq` for the JSON
selection; this is a read-only status lookup:

```bash
DEMO_VOICE="$(ttsbuddy status cli-demo-oncall-summary --key "$DEMO_API_KEY" --json | jq -er '.audio.voice // empty')"
: "${DEMO_VOICE:?No voice was returned for the recorded sample}"
```

## Run

```bash
./demo/cli-demo.sh
```

## Manual Commands

Run these after setting `TTSBUDDY_API_URL` and `DEMO_API_KEY` above and
discovering `DEMO_VOICE` from the sample status:

```bash
mkdir -p out
ttsbuddy speak -f demo/oncall-summary.md --voice "$DEMO_VOICE" --language en --speed 1.0 --key "$DEMO_API_KEY" -o out/oncall-summary.mp3
ttsbuddy speak -f demo/release-notes.md --voice "$DEMO_VOICE" --language en --speed 1.0 --key "$DEMO_API_KEY" --json
ttsbuddy web https://www.ttsbuddy.com/docs/developers/cli --voice "$DEMO_VOICE" --language en --speed 1.0 --key "$DEMO_API_KEY" --no-download
ttsbuddy speak -f demo/oncall-summary.md --voice "$DEMO_VOICE" --language en --speed 1.0 --key "$DEMO_API_KEY" -o - > out/oncall-summary-stdout.mp3
```

## Real API Mode

To intentionally test the script with a real key, run it with
`TTSBUDDY_DEMO_USE_REAL_KEY=1` and an explicit `TTSBUDDY_API_KEY`. Real-key mode
attempts up to four synthesis submissions using the included sample files and
webpage, which can consume the account's plan allowance. The first and fourth
commands submit the same file with the same settings, so the CLI may deduplicate
or rate-limit one. The default demo mode returns fixed audio without generating
new speech. Export the real key from a secret manager before running:

```bash
: "${TTSBUDDY_API_KEY:?Export a real key from your secret manager first}"
export TTSBUDDY_API_KEY
TTSBUDDY_DEMO_USE_REAL_KEY=1 \
TTSBUDDY_API_URL=https://www.ttsbuddy.com/v1/agent-tts \
./demo/cli-demo.sh
```

API keys are created from the TTS Buddy dashboard. See https://www.ttsbuddy.com/docs/developers/api-keys.
