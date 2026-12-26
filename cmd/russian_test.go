package cmd

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

func russianCatalog(t *testing.T, active bool) []byte {
	t.Helper()
	var voices []any
	for _, voice := range api.CuratedVoices() {
		voices = append(voices, voice)
	}
	defaults := map[string]string{}
	if active {
		defaults["ru"] = "ru_m"
		for _, spec := range []struct{ id, name, gender string }{
			{"ru_m", "Алексей", "male"}, {"ru_f", "Ирина", "female"},
		} {
			voices = append(voices, map[string]any{
				"code": spec.id, "name": spec.name, "gender": spec.gender, "language": "Russian",
				"language_code": "ru", "locale_code": "ru", "supported_language_codes": []string{"ru"},
				"engine": "hosted", "sample_rate": 24000, "is_premium": true,
				"preview_url": "/audio/samples/" + strings.ReplaceAll(spec.id, "_", "-") + ".mp3",
			})
		}
	}
	raw, err := json.Marshal(map[string]any{"total_count": len(voices), "voices": voices, "language_defaults": defaults})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRussianCatalogCompatibility(t *testing.T) {
	for _, active := range []bool{false, true} {
		catalog, err := api.ParseHostedCatalog(russianCatalog(t, active))
		if err != nil {
			t.Fatal(err)
		}
		want, first := 321, "st_m1"
		if active {
			want, first = 323, "ru_m"
		}
		voices := api.FilterVoices(catalog.Voices, "RU_ru", "hosted")
		recommendation, ok := api.RecommendedVoice(voices)
		if len(catalog.Voices) != want || len(voices) != want-311 || !ok || recommendation.ID != first {
			t.Fatalf("active=%t got %d total, %d Russian, recommended %s", active, len(catalog.Voices), len(voices), recommendation.ID)
		}
		if active {
			api.SortVoices(voices)
			if voices[0].ID != "ru_m" || voices[1].ID != "ru_f" || *voices[0].MinSpeed != 0.8 || *voices[1].MaxSpeed != 1.5 {
				t.Fatalf("unexpected Russian ordering or speeds: %+v", voices[:2])
			}
		}
	}
	for _, id := range []string{"ru_m", "ru_f"} {
		if !api.IsRetainedVoiceLanguagePair(id, "ru-RU") || api.IsRetainedVoiceLanguagePair(id, "uk") {
			t.Fatalf("bad language pairing for %s", id)
		}
	}
	raw := string(russianCatalog(t, true))
	for _, change := range [][2]string{
		{"Ирина", "Алексей"}, {"ru-f.mp3", "ru-m.mp3"}, {"24000", "44100"},
		{"ru_f", "ru_other"}, {`"ru":"ru_m"`, `"ru":"ru_f"`}, {`"ru":"ru_m"`, ""},
	} {
		if _, err := api.ParseHostedCatalog([]byte(strings.Replace(raw, change[0], change[1], 1))); err == nil {
			t.Errorf("accepted malformed Russian catalog %v", change)
		}
	}
}

func TestRussianSpeakRequest(t *testing.T) {
	for _, tc := range []struct {
		name               string
		active             bool
		lang, voice, speed string
		exit               int
	}{
		{"legacy default", false, "ru", "", "1.2", 0},
		{"legacy unavailable", false, "ru", "ru_f", "1.2", 2},
		{"active default", true, "ru_RU", "", "1.2", 0},
		{"male", true, "ru-RU", "ru_m", "0.8", 0},
		{"female", true, "ru", "ru_f", "1.5", 0},
		{"retained", true, "ru-RU", "st_m2", "1.2", 0},
		{"mismatch", true, "uk", "ru_f", "1.2", 2},
		{"slow default", true, "ru", "", "0.7", 2},
		{"slow explicit", true, "ru", "ru_m", "0.7", 2},
		{"fast", true, "ru", "ru_f", "1.6", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := russianCatalog(t, tc.active)
			var posts atomic.Int32
			server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/voices" {
					_, _ = w.Write(catalog)
					return
				}
				if r.Method == http.MethodPost {
					posts.Add(1)
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					id, exists := body["voice"]
					if body["language"] != "ru" || (tc.voice == "" && exists) || (tc.voice != "" && id != tc.voice) {
						t.Errorf("wire language=%v voice=%v present=%t", body["language"], id, exists)
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r)})
			}))
			env := append(envForTest(t.TempDir(), server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server)
			args := []string{"speak", "Привет", "--language", tc.lang, "--speed", tc.speed, "--no-download"}
			if tc.voice != "" {
				args = append(args, "--voice", tc.voice)
			}
			assertExitCode(t, runCLI(t, env, args...), tc.exit)
			if (tc.exit == 0 && posts.Load() != 1) || (tc.exit != 0 && posts.Load() != 0) {
				t.Errorf("unexpected POST count %d", posts.Load())
			}
		})
	}
}

// Exercise the release gate without credentials, network requests, or synthesis.
func TestRussianReleaseCatalog(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("release gate requires %s", tool)
		}
	}
	check := func(voices []api.Voice, want string) {
		t.Helper()
		data, err := json.Marshal(voices)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", "-c", `source ../tests/acceptance_test.sh && deployed_catalog_count`)
		cmd.Stdin = strings.NewReader(string(data))
		out, err := cmd.CombinedOutput()
		if (err == nil) != (want != "") || strings.TrimSpace(string(out)) != want {
			t.Fatalf("catalog count = %q, err = %v, want %q", out, err, want)
		}
	}
	for _, active := range []bool{false, true} {
		catalog, err := api.ParseHostedCatalog(russianCatalog(t, active))
		if err != nil {
			t.Fatal(err)
		}
		rows := catalog.Voices
		if !active {
			check(rows, "321")
			continue
		}
		check(rows, "323")
		check(rows[:322], "")
		rows[322] = rows[321]
		check(rows, "")
	}
}
