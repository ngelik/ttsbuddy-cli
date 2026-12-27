package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// Keep one HTTP server and one installed command across additions, renames,
// default changes and retirement. No production credentials or jobs are used.
func TestRuntimeCatalogRefresh(t *testing.T) {
	var snapshot atomic.Value
	var posts atomic.Int32
	server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.URL.Path != "/api/v1/voices" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected public catalog request")
			}
			_, _ = w.Write(snapshot.Load().([]byte))
			return
		}
		n := posts.Add(1)
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["language"] != "ga" {
			t.Error("incorrect request language")
		}
		expected := []any{nil, "voice:ga-ie-liam", "voice:ga-ie-aoife"}
		if n > 3 || body["voice"] != expected[n-1] {
			t.Errorf("unexpected voice %v", body["voice"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r)})
	}))
	env := append(envForTest(t.TempDir(), server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	run := func(exit int, args ...string) string {
		t.Helper()
		r := runCLI(t, env, args...)
		assertExitCode(t, r, exit)
		return r.Stdout
	}
	publish := func(retired bool) {
		rows := []map[string]string{{"code": "voice:ga-ie-aoife", "name": "Aoife", "gender": "female", "language": "Irish", "language_code": "ga", "locale_code": "ga-IE", "engine": "hosted", "preview_url": "/audio/samples/ga-ie-aoife.mp3"}}
		id, rev := "voice:ga-ie-liam", "a"
		if retired {
			id, rev = "voice:ga-ie-aoife", "b"
			rows[0]["name"] = "Aoife Nua"
		} else {
			rows = append(rows, map[string]string{"code": id, "name": "Liam", "gender": "male", "language": "Irish", "language_code": "ga", "locale_code": "ga_IE", "engine": "hosted"})
		}
		raw, err := json.Marshal(map[string]any{"schema_version": 1, "catalog_revision": strings.Repeat(rev, 64), "total_count": len(rows), "voices": rows, "language_defaults": map[string]string{"ga": id}, "locale_defaults": map[string]string{"ga-ie": id}})
		if err != nil {
			t.Fatal(err)
		}
		snapshot.Store(raw)
	}
	publish(false)
	args := []string{"voices", "--language", "ga_IE", "--recommended", "--json"}
	assertContains(t, run(0, args...), "Liam", "initial default")
	run(0, "speak", "Dia duit", "--language", "ga", "--no-download")
	run(0, "config", "set", "language", "ga")
	run(0, "config", "set", "voice", "voice:ga-ie-liam")
	run(0, "speak", "Dia duit", "--no-download")
	publish(true)
	assertContains(t, run(0, args...), "Aoife Nua", "updated default")
	run(2, "speak", "Dia duit", "--no-download")
	run(2, "config", "set", "voice", "voice:ga-ie-liam")
	run(2, "speak", "Dia duit", "--voice", "voice:ga-ie-liam", "--no-download")
	run(2, "web", "https://example.org", "--voice", "voice:ga-ie-liam", "--language", "ga")
	run(0, "web", "https://example.org", "--voice", "voice:ga-ie-aoife", "--language", "GA_ie", "--no-download")
	if posts.Load() != 3 {
		t.Errorf("unexpected %d submissions", posts.Load())
	}
}

func TestRuntimeRussianSpeakers(t *testing.T) {
	const third = "voice:ru-olga"
	var snapshot atomic.Value
	var posts atomic.Int32
	server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write(snapshot.Load().([]byte))
			return
		}
		posts.Add(1)
		var request map[string]any
		if json.NewDecoder(r.Body).Decode(&request) != nil || request["language"] != "ru" || request["voice"] != third {
			t.Error("incorrect voice submission")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r)})
	}))
	env := append(envForTest(t.TempDir(), server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server)
	publish := func(idRevision, defaultID string, ids ...string) {
		var rows []map[string]any
		for _, id := range ids {
			rows = append(rows, map[string]any{"code": id, "name": id, "gender": "female", "language": "Russian", "language_code": "ru", "locale_code": "ru", "engine": "hosted", "preview_url": "/audio/samples/catalog-" + strings.Repeat("c", 64) + ".mp3", "min_speed": 1.1, "max_speed": 1.3, "speeds": []float64{1.1, 1.2}})
		}
		raw, err := json.Marshal(map[string]any{"schema_version": 1, "catalog_revision": strings.Repeat(idRevision, 64), "total_count": len(rows), "voices": rows, "language_defaults": map[string]string{"ru": defaultID}})
		if err != nil {
			t.Fatal(err)
		}
		snapshot.Store(raw)
	}
	publish("a", third, "ru_m", "ru_f", third)
	args := []string{"voices", "--language", "ru", "--recommended", "--json"}
	r := runCLI(t, env, args...)
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, third, "new default")
	speak := func(speed string) cliResult {
		return runCLI(t, env, "speak", "Привет", "--language", "ru", "--voice", third, "--speed", speed, "--no-download")
	}
	assertExitCode(t, speak("1"), 2)
	assertExitCode(t, speak("1.3"), 2)
	assertExitCode(t, speak("1.2"), 0)
	publish("b", "ru_f", "ru_f")
	r = runCLI(t, env, args...)
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "ru_f", "remaining speaker")
	assertExitCode(t, speak("1.2"), 2)
	if posts.Load() != 1 {
		t.Fatalf("got %d submissions", posts.Load())
	}
}
