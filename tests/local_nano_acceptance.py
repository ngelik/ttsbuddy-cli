"""Exercise the installed CLI against local agent-tts and real model workers."""

import argparse
import hashlib
import json
import os
import subprocess
import time
import uuid
from pathlib import Path
from urllib.parse import urlparse
from urllib.request import urlopen


def loopback_url(value):
    url = urlparse(value)
    if url.scheme not in {"http", "https"} or url.hostname not in {
        "localhost", "127.0.0.1", "::1"
    } or url.username or url.password:
        raise ValueError("Use a loopback test endpoint")
    return value


def verify_audio(path):
    subprocess.run(
        ["ffmpeg", "-v", "error", "-xerror", "-nostdin", "-i", path,
         "-map", "0:a:0", "-f", "null", "-"],
        check=True,
    )
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--edge", type=loopback_url, required=True)
    parser.add_argument("--runner", type=loopback_url, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--historical-id", help="Owner-bound local job seeded with the pre-cutover article")
    parser.add_argument("--historical-sha256", help="Original generation receipt's audio hash")
    parser.add_argument("--historical-text", type=Path, help="Original English narration input to render with Nano")
    parser.add_argument("--historical-text-sha256", help="Input hash in the original generation receipt")
    options = parser.parse_args()
    if bool(options.historical_text) != bool(options.historical_text_sha256):
        parser.error("Supply the historical text and its expected hash together")
    if options.historical_text:
        if not options.historical_id:
            parser.error("Historical regeneration requires the original job ID and audio hash")
        if hashlib.sha256(options.historical_text.read_bytes()).hexdigest() != options.historical_text_sha256:
            parser.error("Historical input differs from the original generation receipt")
    if bool(options.historical_id) != bool(options.historical_sha256):
        parser.error("Supply the historical job ID and its expected hash together")
    if not os.environ.get("TTSBUDDY_API_KEY"):
        parser.error("Set TTSBUDDY_API_KEY to the local test account credential")
    options.out.mkdir(parents=True, exist_ok=False)
    binary = options.binary.resolve(strict=True)
    env = {k: v for k, v in os.environ.items() if not k.startswith("TTSBUDDY_")}
    env.update({
        "TTSBUDDY_ALLOW_CUSTOM_API_URL": "true",
        "TTSBUDDY_API_URL": options.edge,
        "TTSBUDDY_TTS_API_BASE_URL": options.runner,
        "TTSBUDDY_API_KEY": os.environ["TTSBUDDY_API_KEY"],
        "TTSBUDDY_CONFIG_DIR": str(options.out.resolve() / "config"),
    })

    def run(*args, expected=0):
        for attempt in range(4):
            proc = subprocess.run(
                [binary, *args, "--json"], text=True, capture_output=True, env=env, timeout=180
            )
            if proc.returncode == expected:
                break
            try:
                payload = json.loads(proc.stdout)
                err = payload.get("error", {})
                reason = err.get("reason") or err.get("code")
            except (ValueError, AttributeError):
                reason = "unexpected CLI output"
            if reason != "RATE_LIMITED" or attempt == 3:
                raise RuntimeError(f"{args[0]} exited {proc.returncode} ({reason})")
            # Pro accounts have a minute-scoped POST limit. Retry the identical command
            # with its original key so neighboring local test suites may share an account.
            time.sleep(61)
        if "curated list" in proc.stderr:
            raise RuntimeError("Live discovery fell back to the bundled catalog")
        return json.loads(proc.stdout)

    catalog = run("voices", "--all", "--engine", "nano", "--language", "en")
    curated = run("voices", "--offline", "--engine", "nano", "--language", "en")
    ids = {v["id"] for v in catalog}
    if len(catalog) != len(ids) or len(ids) != 28 or ids != {v["id"] for v in curated}:
        raise RuntimeError("Live and pinned catalog must contain the same 28 Nano voices")
    text = options.out / "reference.txt"
    text.write_text("Listen to a sample of this voice as it reads a sentence aloud.")
    run_id = uuid.uuid4().hex
    results = {"cli_sha256": hashlib.sha256(binary.read_bytes()).hexdigest(),
               "input_sha256": hashlib.sha256(text.read_bytes()).hexdigest(), "jobs": []}

    def speak(voice, language, *, replay=False, source=text, label=None):
        identity = label or voice.replace(":", "-")
        key = f"local-nano-{run_id}-{identity}"
        name = identity + ("-replay" if replay else "")
        path = options.out / (name + ".mp3")
        response = run("speak", "--file", str(source), "--voice", voice, "--language", language,
                       "--speed", "1", "--idempotency-key", key, "--output", str(path))
        digest = verify_audio(path)
        with urlopen(loopback_url(response["audio_url"]), timeout=30) as original:
            if hashlib.sha256(original.read()).hexdigest() != digest:
                raise RuntimeError("Downloaded CLI and provider bytes differ")
        audio = response.get("audio") or {}
        engine, native_voice = ("nano", voice.split(":")[1]) if voice.startswith("nano:") else ("supertonic", "M1")
        if (audio.get("effective_engine"), audio.get("native_voice")) != (engine, native_voice):
            raise RuntimeError(f"The rendered identity for {voice} did not match its request")
        result = {
            "requested_voice": voice, "language": language, "job_id": response["job_id"],
            "effective_engine": engine, "native_voice": native_voice,
            "model_revision": audio.get("model_revision"), "output": path.name,
            "sha256": digest, "bytes": path.stat().st_size,
        }
        results["jobs"].append(result)
        (options.out / "receipt.json").write_text(json.dumps(results, indent=2) + "\n")
        return result

    for voice in sorted(ids):
        speak(voice, "en")
    if len({job["sha256"] for job in results["jobs"]}) != len(ids):
        raise RuntimeError("Distinct requested speakers produced duplicate audio")
    for args in [("st_m1", "en"), ("nano:bf_emma", "fr")]:
        run("speak", "invalid local selection", "--voice", args[0], "--language", args[1],
            "--no-download", expected=2)
    speak("st_m1", "fr")
    first = results["jobs"][0]
    replay = speak(first["requested_voice"], "en", replay=True)
    if replay["job_id"] != first["job_id"] or replay["sha256"] != first["sha256"]:
        raise RuntimeError("Idempotent replay changed the job or output")
    if options.historical_id:
        status = run("status", options.historical_id)
        path = options.out / "pre-cutover-english.mp3"
        run("download", options.historical_id, "--output", str(path))
        historical_sha = verify_audio(path)
        if status.get("job_id") != options.historical_id or historical_sha != options.historical_sha256:
            raise RuntimeError("Historical status or original audio did not match")
        results["historical"] = {"job_id": options.historical_id, "sha256": historical_sha,
                                 "output": path.name}
        if options.historical_text:
            new = speak("nano:af_heart", "en", source=options.historical_text, label="article-nano")
            if new["job_id"] == options.historical_id or new["sha256"] == historical_sha:
                raise RuntimeError("Explicit article regeneration reused the historical job or audio")
            results["historical"]["input_sha256"] = options.historical_text_sha256
            results["historical"]["fresh_job_id"] = new["job_id"]
            original_after = options.out / "pre-cutover-after.mp3"
            run("download", options.historical_id, "--output", str(original_after))
            if verify_audio(original_after) != historical_sha:
                raise RuntimeError("Fresh regeneration altered the original recording")
        (options.out / "receipt.json").write_text(json.dumps(results, indent=2) + "\n")
    print(f"Verified {len(ids)} Nano speakers, French control and idempotent replay.")


if __name__ == "__main__":
    main()
