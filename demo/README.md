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

The pregenerated demo audio uses `st_m1` in English (`en`) at `1.0x` speed.

## Run

```bash
./demo/cli-demo.sh
```

## Manual Commands

```bash
ttsbuddy speak -f demo/oncall-summary.md --voice st_m1 --language en --speed 1.0 --key "$DEMO_API_KEY" -o out/oncall-summary.mp3
ttsbuddy speak -f demo/release-notes.md --voice st_m1 --language en --speed 1.0 --key "$DEMO_API_KEY" --json
ttsbuddy web https://www.ttsbuddy.com/docs/developers/cli --voice st_m1 --language en --speed 1.0 --key "$DEMO_API_KEY" --no-download
ttsbuddy speak -f demo/oncall-summary.md --voice st_m1 --language en --speed 1.0 --key "$DEMO_API_KEY" -o - > out/oncall-summary-stdout.mp3
```

## Real API Mode

To intentionally test the script with a real key, run it with `TTSBUDDY_DEMO_USE_REAL_KEY=1` and an explicit `TTSBUDDY_API_KEY`. Real-key mode requests a new recording with `nano:af_heart`. If `TTSBUDDY_API_URL` is not set, it defaults to `https://www.ttsbuddy.com/v1/agent-tts`.

```bash
TTSBUDDY_DEMO_USE_REAL_KEY=1 TTSBUDDY_API_KEY=ttsb_your_... ./demo/cli-demo.sh
```

API keys are created from the TTS Buddy dashboard. See https://www.ttsbuddy.com/docs/developers/api-keys.
