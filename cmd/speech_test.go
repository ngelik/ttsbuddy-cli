package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/markdown"
)

func TestAccountSpeechControls(t *testing.T) {
	requests := make(chan api.SpeakRequest, 20)
	server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/api/v1/voices" {
			if r.Header.Get("Authorization") != "" {
				t.Error("credentials sent on public lookup")
			}
			row := func(id, language, locale, profile, engine string) any {
				return map[string]any{"code": id, "name": "Speaker", "language": language, "language_code": language, "locale_code": locale, "engine": engine, "gender": "female", "speech_controls": map[string]any{
					"profile": profile, "delivery": []string{"auto", "plain", "poetry", "dialogue"}, "speech_edits": []string{"read_as", "pause", "prosody"}, "input_formats": []string{"text", "ssml"}, "access": "authenticated_account_direct_text",
				}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"schema_version": 1, "catalog_revision": strings.Repeat("a", 64), "total_count": 3,
				"voices":            []any{row("nano:af_heart", "en", "en-us", "english_speech", "nano"), row("ru_f", "ru", "ru", "russian_speech", "hosted"), row("voice:es-es-noa", "es", "es-es", "english_speech", "hosted")},
				"language_defaults": map[string]string{"ru": "ru_f", "en": "nano:af_heart", "es": "voice:es-es-noa"}})
			return
		}
		if r.Method == "POST" {
			var req api.SpeakRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			requests <- req
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r), "meta": map[string]any{"speech_controls": map[string]any{"profile": "english_speech", "preparation": "prepared", "prepared": map[string]any{"read_as": 1, "private": "secret"}}}})
	}))
	home := t.TempDir()
	env := append(envForTest(home, server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server)
	run := func(exit int, args ...string) string {
		t.Helper()
		result := runCLI(t, env, append(args, "--json")...)
		assertExitCode(t, result, exit)
		if !json.Valid([]byte(result.Stdout)) || strings.Contains(result.Stdout, "secret") {
			t.Fatalf("invalid or unsafe output %q", result.Stdout)
		}
		return result.Stdout
	}
	const voice = "voice:en-us-heart"
	hints := run(0, "capabilities", "--voice", voice)
	assertContains(t, hints, "english_speech", "profile")
	if strings.Contains(hints, "nano:") {
		t.Fatal("wire identifier leaked")
	}
	assertContains(t, run(0, "voices", "--language", "ru"), "russian_speech", "profile")
	assertContains(t, run(0, "capabilities", "--language", "es"), "unsupported", "unsupported language")
	assertContains(t, run(0, "speak", "API", "--language", "en", "--delivery", "auto"), "read_as", "preparation")
	auto := <-requests
	if auto.Delivery != "auto" || auto.Voice != "" || auto.Language != "en" {
		t.Fatalf("unexpected auto %+v", auto)
	}
	run(0, "speak", "Ready?", "--language", "en-us", "--voice", voice, "--pitch", "0", "--pitch-range", "1.1")
	pitch := <-requests
	if pitch.Voice != "nano:af_heart" || pitch.Language != "en" || pitch.Prosody == nil || *pitch.Prosody.PitchSemitones != 0 || *pitch.Prosody.PitchRange != 1.1 {
		t.Fatalf("unexpected pitch %+v", pitch)
	}
	const raw = "  😀 ВПН.\r\nЗа́мок."
	path := filepath.Join(home, "text.md")
	edits := filepath.Join(home, "edits.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edits, []byte(`[{"type":"read_as","start":4,"end":7,"expected":"ВПН","value":"ви пи эн"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	run(0, "speak", "--file", path, "--raw", "--speech-edits", edits, "--voice", "ru_f", "--language", "ru")
	manual := <-requests
	if manual.Text != raw || len(manual.SpeechEdits) != 1 || manual.SpeechEdits[0]["expected"] != "ВПН" {
		t.Fatalf("unexpected edits %+v", manual)
	}
	run(0, "speak", "<speak>Hello.</speak>", "--input-format", "ssml", "--voice", voice, "--pitch", "-1")
	if (<-requests).InputFormat != "ssml" {
		t.Fatal("missing format")
	}
	run(0, "status", "test-job")
	for _, args := range [][]string{
		{"speak", "--file", path, "--speech-edits", edits},
		{"speak", "--file", path, "--input-format", "ssml"},
		{"speak", "Hi", "--delivery", "auto", "--pitch", "0"},
		{"speak", "Hi", "--delivery", "plain", "--speech-edits", edits},
		{"speak", "Hi", "--delivery", "unknown"},
		{"speak", "Hola", "--language", "es", "--delivery", "auto"},
		{"speak", "Hi", "--delivery", "plain", "--input-format", "ssml"},
		{"speak", "Hi", "--pitch", "1"},
		{"speak", "Hi", "--voice", voice, "--pitch", "1.1"},
		{"speak", "Hi", "--voice", voice, "--pitch", "NaN"},
		{"speak", "Hi", "--voice", voice, "--pitch-range", "1.001"},
	} {
		run(2, args...)
	}
	if len(requests) > 0 {
		t.Error("invalid control reached paid submission")
	}
}

func TestNarrationMarkupPreservesBreaks(t *testing.T) {
	want := "First\nsecond\n\n— Last?"
	if got := markdown.StripNarration("_First_\r\nsecond\r\n\r\n— **Last?**"); got != want {
		t.Fatalf("lost layout %q", got)
	}
}
