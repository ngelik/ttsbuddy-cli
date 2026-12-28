package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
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
		n := posts.Add(1)
		var language any = "ru"
		if n == 2 {
			language = nil // web --voice retains account language
		}
		var request map[string]any
		if json.NewDecoder(r.Body).Decode(&request) != nil || request["language"] != language || request["voice"] != third {
			t.Error("incorrect voice submission")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r)})
	}))
	env := append(envForTest(t.TempDir(), server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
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
	web := func(speed string) cliResult {
		return runCLI(t, env, "web", "https://example.org", "--voice", third, "--speed", speed, "--no-download")
	}
	assertExitCode(t, web("1.3"), 2)
	assertExitCode(t, web("1.2"), 0)
	publish("b", "ru_f", "ru_f")
	r = runCLI(t, env, args...)
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "ru_f", "remaining speaker")
	assertExitCode(t, speak("1.2"), 2)
	if posts.Load() != 2 {
		t.Fatalf("got %d submissions", posts.Load())
	}
}

func TestRuntimeEnglishAdditions(t *testing.T) {
	const wire, public, named = "nano:af_snow2", "voice:en-us-snow2", "voice:en-us-ellie"
	preview := "/audio/samples/catalog-" + strings.Repeat("c", 64) + ".mp3"
	var snapshot atomic.Value
	var posts atomic.Int32
	server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write(snapshot.Load().([]byte))
			return
		}
		i := int(posts.Add(1)) - 1
		want := []string{wire, named, wire}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || i >= len(want) || body["language"] != "en" || body["voice"] != want[i] {
			t.Errorf("unexpected submission %d: %v", i, body)
		}
		if body["voice"] == wire && body["speed"] != 1.0 {
			t.Errorf("unsupported implicit speed %v", body["speed"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r), "audio": map[string]any{"voice": body["voice"]}})
	}))
	env := append(envForTest(t.TempDir(), server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	run := func(exit int, args ...string) string {
		t.Helper()
		r := runCLI(t, env, args...)
		assertExitCode(t, r, exit)
		return r.Stdout
	}
	publish := func(rev string, ids ...string) {
		var rows []map[string]any
		for _, id := range ids {
			engine := "hosted"
			if id == wire {
				engine = "nano"
			}
			rows = append(rows, map[string]any{"code": id, "name": "Speaker", "gender": "female", "language": "English", "language_code": "en", "locale_code": "en-us", "engine": engine, "preview_url": preview, "max_speed": 3, "speeds": []float64{1, 1.5}})
		}
		raw, err := json.Marshal(map[string]any{"schema_version": 1, "catalog_revision": strings.Repeat(rev, 64), "total_count": len(rows), "voices": rows, "language_defaults": map[string]string{"en": ids[0]}, "locale_defaults": map[string]string{"en-us": ids[0]}})
		if err != nil {
			t.Fatal(err)
		}
		snapshot.Store(raw)
	}
	publish("a", wire)
	args := []string{"voices", "--language", "en-US", "--recommended", "--json"}
	result := run(0, args...)
	assertContains(t, result, public, "new public ID")
	assertContains(t, result, preview, "verified sample")
	run(0, "config", "set", "voice", wire)
	assertContains(t, run(0, "config", "get", "voice"), public, "saved selection")
	speak := []string{"speak", "Hello", "--json", "--no-download"}
	run(2, "speak", "Hello", "--speed", "1.2", "--no-download")
	assertContains(t, run(0, speak...), public, "recording ID")
	publish("b", named, wire)
	assertContains(t, run(0, args...), named, "updated default")
	run(2, "web", "https://example.org", "--language", "en", "--voice", named, "--speed", "1.1")
	run(0, "web", "https://example.org", "--language", "en", "--voice", named, "--no-download")
	publish("c", named)
	run(2, speak...)
	publish("d", named, wire)
	run(0, speak...)
	publish("e", public, wire)
	run(1, "voices", "--all", "--json")
	run(1, speak...)
	if posts.Load() != 3 {
		t.Fatalf("unexpected %d submissions", posts.Load())
	}
}

func TestRuntimeRegionalTarget(t *testing.T) {
	const mexico, spain = "voice:es-mx-noa", "voice:es-es-noa"
	var posts atomic.Int32
	server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version": 1, "catalog_revision": strings.Repeat("f", 64), "total_count": 2,
				"language_defaults": map[string]string{"es": spain},
				"locale_defaults":   map[string]string{"es-mx": mexico, "es-es": spain},
				"voices": []map[string]string{
					{"code": spain, "name": "Noa", "gender": "female", "language": "Spanish", "language_code": "es", "locale_code": "es-es", "engine": "hosted"},
					{"code": mexico, "name": "Noa", "gender": "female", "language": "Spanish", "language_code": "es", "locale_code": "es-mx", "engine": "hosted"},
				},
			})
			return
		}
		n := posts.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		target := "es-mx"
		if n >= 4 {
			// v0.24.0 paired the validated speaker with its base language in
			// the webpage body, but included the requested locale in the key.
			target = "es"
			key := api.GenerateFromContent("https://example.org\nReadable article text for the web command test.", mexico, 1.2, "es-mx")
			if r.Header.Get("Idempotency-Key") != key {
				t.Error("webpage retry changed the v0.24.0 idempotency key")
			}
		}
		pinned := n == 2 || n >= 4
		if body["language"] != target || (pinned && body["voice"] != mexico) || (!pinned && body["voice"] != nil) ||
			(n >= 3 && body["source"] != "webpage") {
			t.Errorf("unexpected regional submission %d: %v", n, body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test-job", "audio_url": sameOriginAudioURL(r)})
	}))
	env := append(envForTest(t.TempDir(), server, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL="+server, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	for target, expected := range map[string]string{"es": spain, "es_MX": mexico} {
		r := runCLI(t, env, "voices", "--language", target, "--recommended", "--json")
		assertExitCode(t, r, 0)
		assertContains(t, r.Stdout, expected, "recommended speaker")
	}
	speak := []string{"speak", "Hola", "--language", "es-MX", "--no-download"}
	assertExitCode(t, runCLI(t, env, speak...), 0)
	assertExitCode(t, runCLI(t, env, append(speak, "--voice", mexico)...), 0)
	assertExitCode(t, runCLI(t, env, append(speak, "--voice", spain)...), 2)
	web := []string{"web", "https://example.org", "--language", "es-MX", "--speed", "1.2", "--no-download"}
	assertExitCode(t, runCLI(t, env, web...), 0)
	assertExitCode(t, runCLI(t, env, append(web, "--voice", spain)...), 2)
	for range 2 {
		assertExitCode(t, runCLI(t, env, append(web, "--voice", mexico)...), 0)
	}
	if posts.Load() != 5 {
		t.Fatalf("unexpected %d submissions", posts.Load())
	}
}
