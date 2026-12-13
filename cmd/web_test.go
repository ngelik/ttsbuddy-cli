package cmd

import (
	"context"
	"encoding/json"
	"github.com/ngelik/ttsbuddy-cli/internal/webpage"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

func TestWebCommandSendsWebpagePayloadWithoutImplicitPreferences(t *testing.T) {
	home := t.TempDir()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><article><h1>Docs Page</h1><p>Readable article text for the web command test.</p></article></body></html>`))
	}))
	defer page.Close()

	var received map[string]interface{}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Idempotency-Key"); got == "" {
			t.Fatal("missing idempotency key")
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "web-job-001",
			"audio_url": "https://example.amazonaws.com/audio.mp3",
			"audio": map[string]interface{}{
				"format": "mp3",
				"voice":  "voice:en-us-heart",
				"speed":  1.2,
			},
			"stats": map[string]interface{}{
				"speech_length_seconds":       12,
				"file_size_bytes":             1024,
				"generation_chars_per_second": 55,
			},
			"meta": map[string]interface{}{
				"request_id":      "req-web",
				"api_version":     "2026-04",
				"source":          "webpage",
				"source_language": "en",
				"target_language": "ru",
				"translated":      true,
			},
		})
	}))

	env := append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", page.URL, "--no-download")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stderr, "Extracted \"Docs Page\"", "stderr")
	assertContains(t, r.Stderr, "Translated en -> ru", "stderr")
	assertContains(t, r.Stderr, "Speech length", "stderr")

	if received["source"] != "webpage" {
		t.Fatalf("source = %v, want webpage", received["source"])
	}
	if received["webpage"] != page.URL {
		t.Fatalf("webpage = %v, want %s", received["webpage"], page.URL)
	}
	if _, ok := received["voice"]; ok {
		t.Fatalf("voice should be omitted when --voice is unset: %#v", received)
	}
	if _, ok := received["language"]; ok {
		t.Fatalf("language should be omitted when --language is unset: %#v", received)
	}
	if _, ok := received["speed"]; ok {
		t.Fatalf("speed should be omitted when --speed is unset: %#v", received)
	}
	if received["translate"] != "auto" {
		t.Fatalf("translate = %v, want auto", received["translate"])
	}
}

func TestWebCommandSendsExplicitVoiceLanguageAndSpeed(t *testing.T) {
	home := t.TempDir()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><article><h1>Docs Page</h1><p>Readable article text for explicit flags.</p></article></body></html>`))
	}))
	defer page.Close()

	var received map[string]interface{}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "web-job-002",
			"audio_url": "https://example.amazonaws.com/audio.mp3",
			"audio": map[string]interface{}{
				"format": "mp3",
				"voice":  "st_f3",
				"speed":  1.1,
			},
			"meta": map[string]interface{}{
				"request_id":  "req-web",
				"api_version": "2026-04",
			},
		})
	}))

	env := append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", page.URL, "--voice", "st_f3", "--language", "ru", "--speed", "1.1", "--no-download")
	assertExitCode(t, r, 0)

	if received["voice"] != "st_f3" {
		t.Fatalf("voice = %v, want st_f3", received["voice"])
	}
	if received["language"] != "ru" {
		t.Fatalf("language = %v, want ru", received["language"])
	}
	if received["speed"] != 1.1 {
		t.Fatalf("speed = %v, want 1.1", received["speed"])
	}
}

func TestWebRejectsUnsupportedLanguageOnlyBeforeFetchOrSubmission(t *testing.T) {
	home := t.TempDir()
	var fetchCalls atomic.Int32
	originalFetch := fetchArticleForWeb
	fetchArticleForWeb = func(context.Context, string, string) (*webpage.Article, error) {
		fetchCalls.Add(1)
		return &webpage.Article{URL: "https://example.com/article", Text: "A test article."}, nil
	}
	t.Cleanup(func() { fetchArticleForWeb = originalFetch })
	var posts atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "web", "https://example.com/article", "--language", "zh", "--idempotency-key", "language-only-zh")
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "selected language is no longer available", "stderr")
	if fetchCalls.Load() != 0 || posts.Load() != 0 {
		t.Fatalf("unsupported language performed work: fetches=%d posts=%d", fetchCalls.Load(), posts.Load())
	}
}

func TestWebRejectsRetiredLanguageVariantsBeforeFetchOrSubmission(t *testing.T) {
	var fetchCalls, posts atomic.Int32
	originalFetch := fetchArticleForWeb
	fetchArticleForWeb = func(context.Context, string, string) (*webpage.Article, error) {
		fetchCalls.Add(1)
		return &webpage.Article{URL: "https://example.com/article", Text: "A test article."}, nil
	}
	t.Cleanup(func() { fetchArticleForWeb = originalFetch })
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	for _, language := range []string{"en-GB", "b", "zh"} {
		t.Run(language, func(t *testing.T) {
			args := []string{"web", "https://example.com/article", "--voice", "st_m1", "--language", language, "--idempotency-key", "stable-owner-key"}
			r := runCLI(t, envForTest(t.TempDir(), apiSrv, "ttsb_test_key"), args...)
			assertExitCode(t, r, 2)
		})
	}
	if fetchCalls.Load() != 0 || posts.Load() != 0 {
		t.Fatalf("unsupported language performed work: fetches=%d posts=%d", fetchCalls.Load(), posts.Load())
	}
}

func TestWebAllowsRetainedLanguageWithoutExplicitVoice(t *testing.T) {
	home := t.TempDir()
	var received map[string]interface{}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method=%s, want POST", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatal(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "status": "completed", "job_id": "web-fr", "audio_url": "https://example.amazonaws.com/audio.mp3"})
	}))
	env := append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", "https://example.com/article", "--language", "fr", "--no-download")
	assertExitCode(t, r, 0)
	if received["language"] != "fr" {
		t.Fatalf("submitted language=%v, want fr", received["language"])
	}
	if _, ok := received["voice"]; ok {
		t.Fatalf("language-only request must leave voice selection to current server preference: %#v", received)
	}
}

func TestWebPreservesNamedVoiceIdentityBeforeSubmission(t *testing.T) {
	home := t.TempDir()
	var received map[string]interface{}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatal(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "status": "completed", "job_id": "web-alias", "audio_url": "https://example.amazonaws.com/audio.mp3"})
	}))
	env := append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", "https://example.com/article", "--voice", "M1+A", "--language", "uk", "--no-download")
	assertExitCode(t, r, 0)
	if received["voice"] != "st_m1" || received["language"] != "uk" {
		t.Fatalf("request alias was not canonicalized: %#v", received)
	}
}

func TestWebCanonicalizesAmericanEnglishForRetainedVoiceAndPreservesRetryKey(t *testing.T) {
	var received map[string]interface{}
	var receivedKeys []string
	var receivedMu sync.Mutex
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			receivedMu.Lock()
			receivedKeys = append(receivedKeys, r.Header.Get("Idempotency-Key"))
			received = body
			receivedMu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "status": "completed", "job_id": "web-en-us", "audio_url": "https://example.amazonaws.com/audio.mp3"})
	}))
	env := append(envForTest(t.TempDir(), apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", "https://example.com/article", "--voice", "voice:en-us-heart", "--language", "en-US", "--speed", "1.2", "--idempotency-key", "owner-web-retry-key", "--no-download")
	assertExitCode(t, r, 0)
	receivedMu.Lock()
	if received["voice"] != "hosted:af_heart" || received["language"] != "en" {
		t.Fatalf("request was not canonicalized: %#v", received)
	}
	if len(receivedKeys) != 1 || receivedKeys[0] != "owner-web-retry-key" {
		t.Fatalf("supplied idempotency key changed: %q", receivedKeys)
	}
	receivedMu.Unlock()
	for range 2 {
		r = runCLI(t, env, "web", "https://example.com/article", "--voice", "voice:en-us-heart", "--language", "en-US", "--speed", "1.2", "--no-download")
		assertExitCode(t, r, 0)
	}
	receivedMu.Lock()
	defer receivedMu.Unlock()
	if len(receivedKeys) != 3 || receivedKeys[1] != receivedKeys[2] {
		t.Fatalf("auto-generated web retry key was not stable: %q", receivedKeys)
	}
	expectedKey := api.GenerateFromContent("https://example.com/article\nReadable article text for the web command test.", "hosted:af_heart", 1.2, "en-us")
	if receivedKeys[1] != expectedKey {
		t.Fatalf("web retry key changed from the original en-us input: got %q, want %q", receivedKeys[1], expectedKey)
	}
}

func TestWebCommandShowsTranslationMetadataFromAsyncSubmit(t *testing.T) {
	home := t.TempDir()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><article><h1>Async Page</h1><p>Readable article text for async translation metadata.</p></article></body></html>`))
	}))
	defer page.Close()

	calls := 0
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success":             true,
				"status":              "processing",
				"job_id":              "web-async-job",
				"retry_after_seconds": 0,
				"meta": map[string]interface{}{
					"request_id":      "req-web",
					"api_version":     "2026-04",
					"source":          "webpage",
					"source_language": "en",
					"target_language": "ru",
					"translated":      true,
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "web-async-job",
			"audio_url": "https://example.amazonaws.com/audio.mp3",
			"meta":      map[string]string{"request_id": "req-web-2", "api_version": "2026-04"},
		})
	}))

	env := append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", page.URL, "--language", "ru", "--voice", "st_f4", "--no-download", "--timeout", "30s")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stderr, "Translated en -> ru", "stderr")
	if calls < 2 {
		t.Fatalf("expected POST and GET calls, got %d", calls)
	}
}

func TestWebCommandRejectsNonHTTPURL(t *testing.T) {
	home := t.TempDir()
	env := append(envForTest(home, "https://example.com/v1/agent-tts", "ttsb_test_key"), "TTSBUDDY_ALLOW_CUSTOM_API_URL=true")
	r := runCLI(t, env, "web", "file:///tmp/article.html", "--no-download")
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "http or https", "stderr")
}

func TestWebCommandUTF16PreflightBoundaries(t *testing.T) {
	var requests atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "web-utf16-job",
			"audio_url": sameOriginAudioURL(r),
			"audio":     map[string]interface{}{"format": "mp3", "voice": "voice:en-us-heart", "speed": 1.2},
		})
	}))

	cases := []struct {
		name     string
		text     string
		rejected bool
	}{
		{name: "ascii at limit", text: strings.Repeat("a", 500_000)},
		{name: "ascii over limit", text: strings.Repeat("a", 500_001), rejected: true},
		{name: "emoji at limit", text: strings.Repeat("😀", 250_000)},
		{name: "emoji over limit", text: strings.Repeat("😀", 250_001), rejected: true},
		{name: "mixed at limit", text: strings.Repeat("a", 499_998) + "😀"},
		{name: "mixed over limit", text: strings.Repeat("a", 499_999) + "😀", rejected: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			fixture := filepath.Join(home, "article.txt")
			if err := os.WriteFile(fixture, []byte(tc.text), 0600); err != nil {
				t.Fatal(err)
			}
			env := envForTest(home, apiSrv, "ttsb_test_key")
			env = append(env, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1", "TTSBUDDY_TEST_WEB_ARTICLE_FILE="+fixture)
			r := runCLI(t, env, "web", "https://example.com/article", "--no-download", "--json")
			if tc.rejected {
				assertExitCode(t, r, 2)
				assertContains(t, r.Stdout, "UTF-16", "stdout")
				return
			}
			assertExitCode(t, r, 0)
		})
	}

	if requests.Load() != 3 {
		t.Fatalf("accepted input reached API %d times, want 3", requests.Load())
	}
}

func TestWebCommandRejectsPrivateNetworkURLBeforeSubmit(t *testing.T) {
	home := t.TempDir()
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><h1>Internal</h1><p>private text should not be submitted.</p></body></html>`))
	}))
	defer private.Close()

	var submitted atomic.Bool
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		submitted.Store(true)
		w.WriteHeader(http.StatusInternalServerError)
	}))

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "web", private.URL, "--no-download")
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "private network", "stderr")
	if submitted.Load() {
		t.Fatal("web command submitted private-network content to API")
	}
}

func TestWebCommandWritesOutputFile(t *testing.T) {
	home := t.TempDir()
	out := filepath.Join(home, "article.mp3")
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><article><h1>Docs Page</h1><p>Readable article text for download.</p></article></body></html>`))
	}))
	defer page.Close()

	audioSrv := httptest.NewServer(mockAudioHandler())
	defer audioSrv.Close()

	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv.URL))
	env := append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	r := runCLI(t, env, "web", page.URL, "-o", out)
	assertExitCode(t, r, 0)

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(data) != "fake-mp3-data-for-testing" {
		t.Fatalf("unexpected output data: %q", string(data))
	}
}
