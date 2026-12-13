package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// --- In-process helper tests ---

func TestReadInputPositionalArg(t *testing.T) {
	text, file, fromStdin, err := readInput([]string{"hello world"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if text != "hello world" {
		t.Errorf("text: got %q", text)
	}
	if file != "" {
		t.Errorf("file should be empty, got %q", file)
	}
	if fromStdin {
		t.Error("fromStdin should be false for positional arg")
	}
}

func sameOriginAudioURL(r *http.Request) string {
	return "http://" + r.Host + "/audio.mp3"
}

func TestReadInputFile(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "test.txt")
	_ = os.WriteFile(path, []byte("file content"), 0600)

	text, file, fromStdin, err := readInput([]string{}, path)
	if err != nil {
		t.Fatal(err)
	}
	if text != "file content" {
		t.Errorf("text: got %q", text)
	}
	if file != path {
		t.Errorf("file: got %q", file)
	}
	if fromStdin {
		t.Error("fromStdin should be false")
	}
}

func TestReadInputFileNotFound(t *testing.T) {
	_, _, _, err := readInput([]string{}, "/nonexistent/path.txt")
	if err == nil {
		t.Fatal("expected error")
	}
	e, ok := err.(*exitError)
	if !ok || e.code != 2 {
		t.Errorf("expected exit 2, got %+v", err)
	}
}

func TestReadInputDirectory(t *testing.T) {
	dir := t.TempDir()
	_, _, _, err := readInput([]string{}, dir)
	if err == nil {
		t.Fatal("expected error for directory")
	}
	e, ok := err.(*exitError)
	if !ok || e.code != 2 {
		t.Errorf("expected exit 2, got %+v", err)
	}
	if !strings.Contains(e.msg, "not a regular file") {
		t.Errorf("expected 'not a regular file' message, got %q", e.msg)
	}
}

func TestReadInputAmbiguous(t *testing.T) {
	_, _, _, err := readInput([]string{"text"}, "file.txt")
	if err == nil {
		t.Fatal("expected error for ambiguous input")
	}
	e, ok := err.(*exitError)
	if !ok || e.code != 2 {
		t.Errorf("expected exit 2, got %+v", err)
	}
}

func TestReadBoundedUnderLimit(t *testing.T) {
	r := strings.NewReader("small input")
	text, err := readBounded(r)
	if err != nil {
		t.Fatal(err)
	}
	if text != "small input" {
		t.Errorf("got %q", text)
	}
}

func TestReadBoundedOverLimit(t *testing.T) {
	// Create data larger than maxInputSize
	big := strings.Repeat("a", maxInputSize+100)
	r := strings.NewReader(big)
	_, err := readBounded(r)
	if err == nil {
		t.Fatal("expected error for over-limit input")
	}
}

func TestIsMarkdownFile(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"test.md", true},
		{"test.markdown", true},
		{"test.MD", true},
		{"test.txt", false},
		{"test.pdf", false},
		{"test", false},
	}
	for _, tc := range cases {
		got := isMarkdownFile(tc.path)
		if got != tc.want {
			t.Errorf("isMarkdownFile(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestIsPermanentErrorAll(t *testing.T) {
	cases := []struct {
		status int
		want   bool
	}{
		{400, true},
		{401, true},
		{403, true},
		{404, true},
		{429, false},
		{500, false},
		{502, false},
		{200, false},
	}
	for _, tc := range cases {
		got := isPermanentError(nil, tc.status)
		if got != tc.want {
			t.Errorf("isPermanentError(_, %d) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestPollDelayDeadlineReturnsResumeActionWithServerHint(t *testing.T) {
	hint := 60
	err := pollDelayDeadlineError("job-poll", time.Now().Add(time.Second), 60*time.Second, &hint)
	if err == nil || err.reason != "POLL_TIMEOUT" || err.retryAfterSeconds != hint || !strings.Contains(err.nextAction, "ttsbuddy status job-poll") {
		t.Fatalf("err=%#v", err)
	}
}

func TestHandleAPIErrorAllCodes(t *testing.T) {
	codes := []struct {
		code     string
		status   int
		exitCode int
		contains string
	}{
		{api.ErrInvalidKey, 401, 1, "api key"},
		{api.ErrInactiveSubscription, 403, 1, "subscription"},
		{api.ErrNoAPIAccess, 403, 1, "api access"},
		{api.ErrUsageLimitExceeded, 403, 1, "minutes"},
		{api.ErrTextTooLong, 400, 2, "500,000"},
		{api.ErrRateLimited, 429, 1, "rate limited"},
		{api.ErrForbidden, 403, 1, "denied"},
	}
	for _, tc := range codes {
		err := handleAPIError(&api.APIResponseError{
			StatusCode: tc.status,
			Response:   api.TTSResponse{Error: &api.APIError{Code: tc.code, Message: "test"}},
		}, tc.status)
		e, ok := err.(*exitError)
		if !ok {
			t.Errorf("code %s: expected *exitError, got %T", tc.code, err)
			continue
		}
		if e.code != tc.exitCode {
			t.Errorf("code %s: exit %d, want %d", tc.code, e.code, tc.exitCode)
		}
		if !strings.Contains(strings.ToLower(e.msg), tc.contains) {
			t.Errorf("code %s: message %q should contain %q", tc.code, e.msg, tc.contains)
		}
	}
}

// --- Subprocess tests ---

func TestSpeakNoInput(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "speak")
	assertExitCode(t, r, 2)
}

func TestSpeakJSONAndDashO(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "speak", "--json", "-o", "-", "test")
	assertExitCode(t, r, 2)
}

func TestSpeakNoAPIKey(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "speak", "hello")
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "ttsbuddy auth email", "stderr")
	assertContains(t, r.Stderr, "ttsbuddy auth browser", "stderr")
	assertNotContains(t, r.Stderr, "auth email | auth browser", "stderr")
}

func TestSpeakInline(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv))
	home := t.TempDir()
	out := filepath.Join(home, "out.mp3")

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out)
	assertExitCode(t, r, 0)

	if _, err := os.Stat(out); os.IsNotExist(err) {
		t.Error("output file should exist")
	}
}

func TestSpeakRefreshesSameJobForStaleCachedDownload(t *testing.T) {
	audioSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stale.mp3" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("stale signed URL"))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("fresh-mp3-data"))
	}))

	var posts, reads atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		audioPath := "/stale.mp3"
		const jobID = "stale-job"
		switch r.Method {
		case http.MethodPost:
			if posts.Add(1) > 1 || r.Header.Get("Idempotency-Key") == "" {
				http.Error(w, "duplicate job", http.StatusConflict)
				return
			}
		case http.MethodGet:
			if r.URL.Query().Get("id") != jobID || reads.Add(1) > 1 {
				http.Error(w, "wrong job", http.StatusBadRequest)
				return
			}
			audioPath = "/fresh.mp3"
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    jobID,
			"audio_url": audioSrv + audioPath,
			"audio": map[string]interface{}{
				"format": "mp3",
				"voice":  "voice:en-us-heart",
				"speed":  1.2,
			},
			"meta": map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))

	home := t.TempDir()
	out := filepath.Join(home, "out.mp3")
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out, "--quiet")

	assertExitCode(t, r, 0)
	if r.Stderr != "" {
		t.Errorf("--quiet should suppress recovered stale download output, got: %q", r.Stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("cannot read output: %v", err)
	}
	if string(data) != "fresh-mp3-data" {
		t.Errorf("output = %q, want fresh audio", data)
	}
	if posts.Load() != 1 || reads.Load() != 1 {
		t.Fatalf("expected one submission and one refresh, got %d POSTs and %d reads", posts.Load(), reads.Load())
	}
}

func TestZeroDelayDoesNotGeneratePollingStorm(t *testing.T) {
	for _, action := range []string{"speak", "download", "status"} {
		t.Run(action, func(t *testing.T) {
			var gets atomic.Int32
			server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					gets.Add(1)
				}
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": true, "status": "processing", "job_id": "original", "retry_after_seconds": 0,
				})
			}))
			args := []string{action, "original", "--json", "--timeout", "100ms"}
			if action == "status" {
				args = append(args, "--watch")
			}
			result := runCLI(t, envForTest(t.TempDir(), server, "ttsb_test_key"), args...)
			assertExitCode(t, result, 1)
			assertContains(t, result.Stdout, "POLL_TIMEOUT", "stdout")
			assertContains(t, result.Stdout, "original", "stdout")
			var want int32
			if action != "speak" {
				want = 1 // Only the explicit recovery read.
			}
			if got := gets.Load(); got != want {
				t.Fatalf("got %d status requests in 100ms, want %d", got, want)
			}
		})
	}
}

func TestSpeakJSON(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--json")
	assertExitCode(t, r, 0)
	assertValidJSON(t, r.Stdout)
	assertContains(t, r.Stdout, "completed", "stdout")
	// --json should not produce human output on stderr
	if r.Stderr != "" {
		t.Errorf("--json should not write to stderr, got: %q", r.Stderr)
	}
}

func TestSpeakUTF16PreflightBoundaries(t *testing.T) {
	var requests atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "utf16-job",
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
			input := filepath.Join(home, "input.txt")
			if err := os.WriteFile(input, []byte(tc.text), 0600); err != nil {
				t.Fatal(err)
			}
			r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "--file", input, "--no-download", "--json")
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

func TestSpeakQuietAndJSONSuppressPollingProgress(t *testing.T) {
	tests := []struct {
		name string
		args func(string) []string
		json bool
	}{
		{
			name: "quiet",
			args: func(home string) []string {
				return []string{"speak", "hello", "--quiet", "--output", filepath.Join(home, "quiet.mp3"), "--timeout", "10s"}
			},
		},
		{
			name: "json",
			args: func(string) []string {
				return []string{"speak", "hello", "--json", "--timeout", "10s"}
			},
			json: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gets atomic.Int32
			apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/audio.mp3" {
					w.Header().Set("Content-Type", "audio/mpeg")
					_, _ = w.Write([]byte("async-poll-audio"))
					return
				}
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusAccepted)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"success":             true,
						"status":              "processing",
						"job_id":              "async-poll-job",
						"retry_after_seconds": 0,
					})
					return
				}
				if r.Method == http.MethodGet {
					if gets.Add(1) == 1 {
						_ = json.NewEncoder(w).Encode(map[string]any{
							"success":             true,
							"status":              "processing",
							"job_id":              "async-poll-job",
							"retry_after_seconds": 0,
							"progress":            map[string]any{"phase": "processing", "percent": 50},
						})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"success":   true,
						"status":    "completed",
						"job_id":    "async-poll-job",
						"audio_url": sameOriginAudioURL(r),
					})
				}
			}))
			home := t.TempDir()

			r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), tc.args(home)...)
			assertExitCode(t, r, 0)
			if got := gets.Load(); got < 2 {
				t.Fatalf("polls = %d, want processing and completed responses", got)
			}
			if r.Stderr != "" {
				t.Fatalf("%s leaked polling progress to stderr: %q", tc.name, r.Stderr)
			}
			if tc.json {
				assertValidJSON(t, r.Stdout)
				assertContains(t, r.Stdout, `"status": "completed"`, "stdout")
			} else {
				if r.Stdout != "" {
					t.Fatalf("quiet mode wrote to stdout: %q", r.Stdout)
				}
				got, err := os.ReadFile(filepath.Join(home, "quiet.mp3"))
				if err != nil {
					t.Fatalf("quiet output file: %v", err)
				}
				if string(got) != "async-poll-audio" {
					t.Fatalf("quiet output bytes = %q, want fixture audio", got)
				}
			}
		})
	}
}

func TestSpeakJSONPreservesProgressAndStats(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "json-stats-job",
			"audio":     map[string]string{"effective_engine": "private-renderer", "native_voice": "private-speaker", "model_revision": "private-revision"},
			"audio_url": sameOriginAudioURL(r),
			"progress": map[string]interface{}{
				"phase": "finalizing",
			},
			"stats": map[string]interface{}{
				"characters_count":            200,
				"speech_length_seconds":       10,
				"file_size_bytes":             1024,
				"generation_chars_per_second": 20,
			},
			"meta": map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--json")
	assertExitCode(t, r, 0)
	assertValidJSON(t, r.Stdout)
	assertContains(t, r.Stdout, "\"progress\"", "stdout")
	assertContains(t, r.Stdout, "\"stats\"", "stdout")
	assertNotContains(t, r.Stdout, "private-renderer", "stdout")
	assertNotContains(t, r.Stdout, "private-speaker", "stdout")
	assertNotContains(t, r.Stdout, "private-revision", "stdout")
	if r.Stderr != "" {
		t.Errorf("--json should not write to stderr, got: %q", r.Stderr)
	}
}

func TestSpeakOutputJSONDownloadsAndAddsLocalMetadata(t *testing.T) {
	const audio = "speak-json-download-bytes"
	audioSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte(audio))
	}))
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":   true,
			"status":    "completed",
			"job_id":    "speak-json-download-job",
			"audio_url": audioSrv + "/audio.mp3",
			"audio": map[string]any{
				"format":           "mp3",
				"voice":            "voice:en-us-heart",
				"speed":            1.2,
				"duration_seconds": 4.25,
				"duration_source":  "estimated",
			},
			"stats": map[string]any{"speech_length_seconds": 4.25, "duration_source": "estimated"},
		})
	}))
	home := t.TempDir()
	out := filepath.Join(home, "speak.mp3")
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--output", out, "--json")
	assertExitCode(t, r, 0)
	assertValidJSON(t, r.Stdout)
	if r.Stderr != "" {
		t.Fatalf("JSON output should not write stderr: %q", r.Stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["status"] != "completed" || payload["audio_url"] == nil || payload["download"] == nil {
		t.Fatalf("unexpected combined JSON: %#v", payload)
	}
	download := payload["download"].(map[string]any)
	absOut, _ := filepath.Abs(out)
	if download["path"] != absOut || int(download["bytes"].(float64)) != len(audio) {
		t.Fatalf("download metadata=%#v", download)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != audio {
		t.Fatalf("saved bytes=%q err=%v", got, err)
	}
}

func TestSpeakNoDownload(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stderr, audioSrv, "stderr should contain audio URL")
}

func TestSpeakRejectsNoDownloadWithOutputBeforeSubmission(t *testing.T) {
	var posts atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
	}))
	home := t.TempDir()
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download", "--output", filepath.Join(home, "audio.mp3"))
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "mutually exclusive", "stderr")
	if posts.Load() != 0 {
		t.Fatal("conflicting flags reached synthesis")
	}
}

func TestSpeakNoDownloadShowsFriendlyStats(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "stats-job",
			"audio_url": audioSrv + "/audio.mp3",
			"audio": map[string]interface{}{
				"format":           "mp3",
				"voice":            "voice:en-us-heart",
				"speed":            1.2,
				"duration_seconds": 65,
				"file_size_bytes":  int64(2048),
			},
			"stats": map[string]interface{}{
				"characters_count":            1200,
				"speech_length_seconds":       65,
				"file_size_bytes":             2048,
				"generation_seconds":          4,
				"generation_chars_per_second": 300,
			},
			"meta": map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stderr, "Speech length: 1m5s", "stderr")
	assertContains(t, r.Stderr, "MP3 size: 2.0 KB", "stderr")
	assertContains(t, r.Stderr, "Generation speed: 300 chars/sec", "stderr")
	assertContains(t, r.Stderr, "Job ID: stats-job", "stderr")
}

func TestSpeakAuthError(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   map[string]string{"code": "INVALID_KEY", "message": "bad key"},
			"meta":    map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_bad_key"), "speak", "hello")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "API key", "stderr")
}

func TestSpeakExpired(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"status":  "expired",
			"job_id":  "j1",
			"error":   map[string]string{"code": "FILE_EXPIRED", "message": "expired"},
			"meta":    map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "expired", "stderr")
}

func TestSpeakMissingAudioURL(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"status":  "completed",
			"job_id":  "j1",
			// No audio_url
			"meta": map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	// --no-download should still fail
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "no audio URL", "stderr")

	// --json should also fail (audio_url check is now before JSON emit)
	r2 := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--json")
	assertExitCode(t, r2, 1)
	assertValidJSON(t, r2.Stdout) // Execute() wraps error as CLI_ERROR JSON
	assertContains(t, r2.Stdout, "CLI_ERROR", "stdout")
}

func TestSpeakJSONRejectsUnsafeAudioURL(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": "http://evil.example/audio.mp3",
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--json")
	assertExitCode(t, r, 1)
	assertValidJSON(t, r.Stdout)
	assertContains(t, r.Stdout, "CLI_ERROR", "stdout")
	assertContains(t, r.Stdout, "refusing to download over insecure HTTP", "stdout")
	assertNotContains(t, r.Stdout, "evil.example/audio.mp3", "stdout")
	assertNotContains(t, r.Stderr, "evil.example/audio.mp3", "stderr")
}

func TestSpeakNoDownloadRejectsUnsafeAudioURL(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": "http://evil.example/audio.mp3",
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "refusing to download over insecure HTTP", "stderr")
	assertNotContains(t, r.Stderr, "evil.example/audio.mp3", "stderr")
	assertNotContains(t, r.Stdout, "evil.example/audio.mp3", "stdout")
}

func TestSpeakRejectsMalformedAudioURLWithoutLeakingRawURL(t *testing.T) {
	const malformedURL = "http://%zz/path?token=secret-token"

	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": malformedURL,
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))

	tests := []struct {
		name       string
		args       []string
		wantJSON   bool
		wantOutput func(cliResult) string
	}{
		{
			name:       "json",
			args:       []string{"speak", "hello", "--json"},
			wantJSON:   true,
			wantOutput: func(r cliResult) string { return r.Stdout },
		},
		{
			name:       "no-download",
			args:       []string{"speak", "hello", "--no-download"},
			wantOutput: func(r cliResult) string { return r.Stderr },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), tt.args...)
			assertExitCode(t, r, 1)
			if tt.wantJSON {
				assertValidJSON(t, r.Stdout)
				assertContains(t, r.Stdout, "CLI_ERROR", "stdout")
			}
			assertContains(t, tt.wantOutput(r), "invalid audio URL in API response", "output")
			assertNotContains(t, r.Stdout, malformedURL, "stdout")
			assertNotContains(t, r.Stderr, malformedURL, "stderr")
			assertNotContains(t, r.Stdout, "%zz", "stdout")
			assertNotContains(t, r.Stderr, "%zz", "stderr")
			assertNotContains(t, r.Stdout, "secret-token", "stdout")
			assertNotContains(t, r.Stderr, "secret-token", "stderr")
		})
	}
}

func TestSpeakDownloadFailureRedactsSignedAudioURL(t *testing.T) {
	var sawSignedQuery atomic.Bool
	audioSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("X-Amz-Signature") == "supersecret" && r.URL.Query().Get("token") == "abc" {
			sawSignedQuery.Store(true)
		}
		http.Error(w, "not available", http.StatusTeapot)
	}))
	signedURL := audioSrv + "/audio.mp3?X-Amz-Signature=supersecret&token=abc#frag"

	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": signedURL,
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))

	home := t.TempDir()
	out := filepath.Join(t.TempDir(), "audio.mp3")
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out, "--idempotency-key", "fixed")
	assertExitCode(t, r, 1)
	if !sawSignedQuery.Load() {
		t.Fatal("download request did not preserve signed query parameters")
	}
	assertContains(t, r.Stderr, "Download failed:", "stderr")
	assertContains(t, r.Stderr, "Audio URL: "+audioSrv+"/audio.mp3", "stderr")
	assertNotContains(t, r.Stderr, signedURL, "stderr")
	assertNotContains(t, r.Stderr, "X-Amz-Signature", "stderr")
	assertNotContains(t, r.Stderr, "supersecret", "stderr")
	assertNotContains(t, r.Stderr, "token=abc", "stderr")
	assertNotContains(t, r.Stderr, "#frag", "stderr")
}

func TestSpeakDownloadNetworkFailureRedactsSignedURLInError(t *testing.T) {
	signedURL := "http://127.0.0.1:1/audio.mp3?X-Amz-Signature=supersecret&token=abc#frag"
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": signedURL,
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))

	home := t.TempDir()
	out := filepath.Join(t.TempDir(), "audio.mp3")
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out, "--idempotency-key", "fixed")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "Download failed:", "stderr")
	assertContains(t, r.Stderr, "Audio URL: http://127.0.0.1:1/audio.mp3", "stderr")
	assertNotContains(t, r.Stderr, signedURL, "stderr")
	assertNotContains(t, r.Stderr, "X-Amz-Signature", "stderr")
	assertNotContains(t, r.Stderr, "supersecret", "stderr")
	assertNotContains(t, r.Stderr, "token=abc", "stderr")
	assertNotContains(t, r.Stderr, "#frag", "stderr")
}

func TestSpeakStdoutDownloadFailureRedactsSignedURLInOuterError(t *testing.T) {
	signedURL := "http://127.0.0.1:1/audio.mp3?X-Amz-Signature=supersecret&token=abc#frag"
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": signedURL,
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))

	home := t.TempDir()
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", "-", "--idempotency-key", "fixed")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "Download failed:", "stderr")
	assertContains(t, r.Stderr, "Error: download failed", "stderr")
	assertNotContains(t, r.Stderr, signedURL, "stderr")
	assertNotContains(t, r.Stderr, "X-Amz-Signature", "stderr")
	assertNotContains(t, r.Stderr, "supersecret", "stderr")
	assertNotContains(t, r.Stderr, "token=abc", "stderr")
	assertNotContains(t, r.Stderr, "#frag", "stderr")
}

func TestSpeakDownloadFailureRedactsSignedURLWithUserinfo(t *testing.T) {
	signedURL := "http://user:password@127.0.0.1:1/audio.mp3?token=abc#frag"
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "j1",
			"audio_url": signedURL,
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))

	home := t.TempDir()
	out := filepath.Join(t.TempDir(), "audio.mp3")
	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out, "--idempotency-key", "fixed")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "Download failed:", "stderr")
	assertContains(t, r.Stderr, "Audio URL: http://127.0.0.1:1/audio.mp3", "stderr")
	assertNotContains(t, r.Stderr, signedURL, "stderr")
	assertNotContains(t, r.Stderr, "user:", "stderr")
	assertNotContains(t, r.Stderr, "password", "stderr")
	assertNotContains(t, r.Stderr, "token=abc", "stderr")
	assertNotContains(t, r.Stderr, "#frag", "stderr")
}

func TestSpeakAsync(t *testing.T) {
	calls := 0
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method == "POST" {
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success":             true,
				"status":              "processing",
				"job_id":              "async-job",
				"status_url":          "/v1/agent-tts?id=async-job",
				"retry_after_seconds": 0,
				"meta":                map[string]string{"request_id": "r1", "api_version": "2026-04"},
			})
			return
		}
		// GET - return completed on second poll
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "async-job",
			"audio_url": audioSrv + "/audio.mp3",
			"stats": map[string]interface{}{
				"speech_length_seconds":       5,
				"file_size_bytes":             25,
				"generation_chars_per_second": 10,
			},
			"meta": map[string]string{"request_id": "r2", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()
	out := filepath.Join(home, "async.mp3")

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out, "--timeout", "30s")
	assertExitCode(t, r, 0)
	if _, err := os.Stat(out); os.IsNotExist(err) {
		t.Error("output file should exist after async completion")
	}
	assertContains(t, r.Stderr, "Queued", "stderr")
	assertContains(t, r.Stderr, "Speech length", "stderr")
}

func TestSpeakMarkdownStrip(t *testing.T) {
	var receivedBody string
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		receivedBody = string(body)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "md-job",
			"audio_url": sameOriginAudioURL(r),
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()
	mdFile := filepath.Join(home, "test.md")
	_ = os.WriteFile(mdFile, []byte("# Hello\n\nThis is **bold** text."), 0600)

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "-f", mdFile, "--no-download")
	assertExitCode(t, r, 0)

	// The sent text should not contain markdown syntax
	if strings.Contains(receivedBody, "# Hello") {
		t.Error("markdown heading should have been stripped")
	}
	if strings.Contains(receivedBody, "**") {
		t.Error("bold markers should have been stripped")
	}
}

func TestSpeakLocaleVoiceFlag(t *testing.T) {
	var received map[string]interface{}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Fatalf("decoding request body: %v", err)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "lang-job",
			"audio_url": sameOriginAudioURL(r),
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "-v", "st_m1", "--language", "uk", "привіт", "--no-download")
	assertExitCode(t, r, 0)

	if received["voice"] != "st_m1" {
		t.Fatalf("voice: got %v", received["voice"])
	}
	if received["language"] != "uk" {
		t.Fatalf("language: got %v", received["language"])
	}
	if received["speed"] != 1.2 {
		t.Fatalf("speed: got %v", received["speed"])
	}
}

func TestSpeakCanonicalizesAmericanEnglishAliasForRetainedVoice(t *testing.T) {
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
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "status": "completed", "job_id": "en-us-job", "audio_url": sameOriginAudioURL(r)})
	}))
	r := runCLI(t, envForTest(t.TempDir(), apiSrv, "ttsb_test_key"), "speak", "hello", "--voice", "voice:en-us-heart", "--language", "en-US", "--idempotency-key", "owner-retry-key", "--no-download")
	assertExitCode(t, r, 0)
	receivedMu.Lock()
	if received["voice"] != "hosted:af_heart" || received["language"] != "en" {
		t.Fatalf("request was not canonicalized: %#v", received)
	}
	if len(receivedKeys) != 1 || receivedKeys[0] != "owner-retry-key" {
		t.Fatalf("supplied idempotency key changed: %q", receivedKeys)
	}
	receivedMu.Unlock()
	for range 2 {
		r = runCLI(t, envForTest(t.TempDir(), apiSrv, "ttsb_test_key"), "speak", "hello", "--voice", "voice:en-us-heart", "--language", "en-US", "--no-download")
		assertExitCode(t, r, 0)
	}
	receivedMu.Lock()
	defer receivedMu.Unlock()
	if len(receivedKeys) != 3 || receivedKeys[1] == "" || receivedKeys[1] != receivedKeys[2] {
		t.Fatalf("auto-generated idempotency key was not stable: %q", receivedKeys)
	}
	expectedKey := api.GenerateFromContent("hello", "hosted:af_heart", 1.2, "en-us")
	if receivedKeys[1] != expectedKey {
		t.Fatalf("auto-generated key changed from the original en-us input: got %q, want %q", receivedKeys[1], expectedKey)
	}
}

func TestSpeakStillRejectsUnsupportedEnglishAndLanguageAliasesBeforePOST(t *testing.T) {
	var posts atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	for _, tc := range []struct{ voice, language string }{{"st_m1", "en-GB"}, {"voice:en-gb-emma", "b"}, {"st_m1", "zh"}, {"invalid:af_heart", "en"}, {"invalid:bf_emma", "en"}} {
		t.Run(tc.voice+"-"+tc.language, func(t *testing.T) {
			r := runCLI(t, envForTest(t.TempDir(), apiSrv, "ttsb_test_key"), "speak", "hello", "--voice", tc.voice, "--language", tc.language, "--no-download")
			assertExitCode(t, r, 2)
		})
	}
	if posts.Load() != 0 {
		t.Fatalf("unsupported language reached API: %d POSTs", posts.Load())
	}
}

func TestSpeakConfiguredLanguage(t *testing.T) {
	var received map[string]interface{}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Fatalf("decoding request body: %v", err)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"status":    "completed",
			"job_id":    "lang-job",
			"audio_url": sameOriginAudioURL(r),
			"meta":      map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, append(envForTest(home, apiSrv, "ttsb_test_key"), "TTSBUDDY_LANGUAGE=uk"), "speak", "-v", "st_m1", "привіт", "--no-download")
	assertExitCode(t, r, 0)

	if received["language"] != "uk" {
		t.Fatalf("language: got %v", received["language"])
	}
}

func TestSpeakRejectsRetiredVoiceBeforePOSTEvenWithFreshIdempotencyKey(t *testing.T) {
	var posts atomic.Int32
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{name: "explicit retired ID with unused key", args: []string{"speak", "hello", "-v", "voice:en-us-retired", "--idempotency-key", "never-seen-retired-key"}},
		{name: "retired saved preference", args: []string{"speak", "hello"}, env: []string{"TTSBUDDY_VOICE=voice:en-gb-retired"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			env := envForTest(home, apiSrv, "ttsb_test_key")
			env = append(env, tc.env...)
			r := runCLI(t, env, tc.args...)
			assertExitCode(t, r, 2)
			assertContains(t, r.Stderr, "no longer available", "stderr")
			if posts.Load() != 0 {
				t.Fatalf("retired request reached API: POST count=%d", posts.Load())
			}
		})
	}
}

func TestSpeakRejectsLanguageForRetiredVoice(t *testing.T) {
	home := t.TempDir()
	env := append(envForTest(home, "https://example.com/v1/agent-tts", "ttsb_test_key"), "TTSBUDDY_ALLOW_CUSTOM_API_URL=true")
	r := runCLI(t, env, "speak", "-v", "ff_siwis", "--language", "fr", "bonjour")
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "ttsbuddy voices", "stderr")
}

// --- Regression tests ---

func TestSpeakNoDownloadMissingURL(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true, "status": "completed", "job_id": "j1",
			"meta": map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download")
	assertExitCode(t, r, 1)
}

func TestSpeakSavesLastJob(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--no-download")
	assertExitCode(t, r, 0)

	// last_job.json should exist
	ljPath := filepath.Join(home, ".ttsbuddy", "last_job.json")
	if _, err := os.Stat(ljPath); os.IsNotExist(err) {
		t.Error("last_job.json should be created after successful speak")
	}
}

func TestSpeakUnknownPollStatus(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true, "status": "processing", "job_id": "j1",
				"retry_after_seconds": 0,
				"meta":                map[string]string{"request_id": "r1", "api_version": "2026-04"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true, "status": "new_thing_never_seen", "job_id": "j1",
			"meta": map[string]string{"request_id": "r2", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--timeout", "5s")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "unknown status", "stderr")
	assertNotContains(t, r.Stderr, "new_thing_never_seen", "stderr")
}

// --- Stdout download tests (subprocess) ---

func TestSpeakDashOStdout(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", "-")
	assertExitCode(t, r, 0)
	// stdout should contain the audio bytes
	if !strings.Contains(r.Stdout, "fake-mp3-data") {
		t.Errorf("stdout should contain audio data, got %d bytes", len(r.Stdout))
	}
}

// --- Additional in-process helper tests ---

func TestMinDuration(t *testing.T) {
	if minDuration(3*time.Second, 5*time.Second) != 3*time.Second {
		t.Error("should return smaller")
	}
	if minDuration(10*time.Second, 5*time.Second) != 5*time.Second {
		t.Error("should return smaller")
	}
}

func TestGetResolvedValueAllKeys(t *testing.T) {
	r := &config.ResolvedConfig{
		APIKey:        "ttsb_abc_secret",
		Voice:         "voice:en-gb-emma",
		Speed:         0.8,
		PollTimeout:   "5m",
		OutputDir:     "/tmp",
		APIURL:        "https://api.example.com",
		TTSAPIBaseURL: "https://tts.example.com",
	}
	cases := []struct {
		key  string
		want string
	}{
		{"key", "ttsb_abc_..."},
		{"api_key", "ttsb_abc_..."},
		{"voice", "voice:en-gb-emma"},
		{"speed", "0.8"},
		{"timeout", "5m"},
		{"output_dir", "/tmp"},
		{"api_url", "https://api.example.com"},
		{"tts_api_base_url", "https://tts.example.com"},
		{"nonexistent", ""},
	}
	for _, tc := range cases {
		got := getResolvedValue(r, tc.key)
		if got != tc.want {
			t.Errorf("getResolvedValue(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}
}

// --- More polling/error coverage ---

func TestSpeakAsyncTimeout(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true, "status": "processing", "job_id": "slow-job",
				"retry_after_seconds": 0,
				"meta":                map[string]string{"request_id": "r1", "api_version": "2026-04"},
			})
			return
		}
		// Always return processing
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true, "status": "processing", "job_id": "slow-job",
			"retry_after_seconds": 0,
			"meta":                map[string]string{"request_id": "r2", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--timeout", "2s")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stderr, "timed out", "stderr")
}

func TestSpeakPollPermanentError(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true, "status": "processing", "job_id": "perm-job",
				"retry_after_seconds": 0,
				"meta":                map[string]string{"request_id": "r1", "api_version": "2026-04"},
			})
			return
		}
		// GET returns 401 (permanent)
		w.WriteHeader(401)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   map[string]string{"code": "INVALID_KEY", "message": "bad key"},
			"meta":    map[string]string{"request_id": "r2", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--timeout", "30s")
	assertExitCode(t, r, 1)
	// Should fail fast, not spin for 30s
	assertContains(t, r.Stderr, "API key", "stderr")

	r = runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "--json", "--timeout", "30s")
	assertExitCode(t, r, 1)
	var result api.CLIError
	if err := json.Unmarshal([]byte(r.Stdout), &result); err != nil {
		t.Fatal(err)
	}
	e := result.Error
	if e.Action == nil || e.Action.Type != "authenticate" || e.Details["job_id"] != "perm-job" || e.Retryable {
		t.Fatalf("expected authentication first with the original job ID: %#v", e)
	}
}

func TestSpeakQuietMode(t *testing.T) {
	audioSrv := startMockAPI(t, mockAudioHandler())
	apiSrv := startMockAPI(t, mockCompletedHandler(audioSrv))
	home := t.TempDir()
	out := filepath.Join(home, "quiet.mp3")

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "speak", "hello", "-o", out, "--quiet")
	assertExitCode(t, r, 0)
	if r.Stderr != "" {
		t.Errorf("--quiet should suppress stderr, got: %q", r.Stderr)
	}
}

func TestStatusPollPermanentError(t *testing.T) {
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   map[string]string{"code": "NOT_FOUND", "message": "gone"},
			"meta":    map[string]string{"request_id": "r1", "api_version": "2026-04"},
		})
	}))
	home := t.TempDir()

	r := runCLI(t, envForTest(home, apiSrv, "ttsb_test_key"), "status", "gone-job", "--watch", "--timeout", "30s")
	assertExitCode(t, r, 1)
}

// Ensure speak uses the config module correctly
func init() {
	_ = config.DefaultVoice // import used
}

func TestSpeakDefaultedAndSavedVoiceDistinguished(t *testing.T) {
	posts := make(chan api.SpeakRequest, 10)
	endpoint := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req api.SpeakRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		posts <- req
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "completed", "job_id": "test", "audio_url": sameOriginAudioURL(r)})
	}))
	env := envForTest(t.TempDir(), endpoint, "ttsb_test_key")
	for _, tc := range []struct {
		args            []string
		voice, language string
	}{
		{nil, "hosted:af_heart", "en"}, {[]string{"--language", "de"}, "", "de"},
		{[]string{"--voice", "voice:en-gb-emma", "--language", "en-GB"}, "hosted:bf_emma", "en"},
	} {
		args := append([]string{"speak", "test", "--no-download"}, tc.args...)
		got := runCLI(t, env, args...)
		assertExitCode(t, got, 0)
		var actual api.SpeakRequest
		select {
		case actual = <-posts:
		default:
			t.Fatal("submission was missing")
		}
		if actual.Voice != tc.voice || actual.Language != tc.language {
			t.Fatalf("wrong request %+v", actual)
		}
	}
	assertExitCode(t, runCLI(t, env, "config", "set", "voice", "st_m1"), 0)
	old := runCLI(t, env, "speak", "saved stale default", "--no-download")
	assertExitCode(t, old, 2)
	assertContains(t, old.Stderr, "ttsbuddy voices", "stderr")
	if len(posts) != 0 {
		t.Fatalf("stale English selection reached API, got %d submissions", len(posts))
	}
}

func TestPollBackoffRespectsHintsAndCapsLocalDelay(t *testing.T) {
	zero, fast, slow := 0, 1, 45
	var previous time.Duration
	for _, tc := range []struct {
		hint *int
		want time.Duration
	}{
		{&zero, 2 * time.Second}, {&fast, 3 * time.Second}, {nil, 4500 * time.Millisecond},
		{&slow, 45 * time.Second}, {&zero, 15 * time.Second}, {nil, 15 * time.Second},
	} {
		got, _ := nextPollDelay(previous, tc.hint)
		if got != tc.want {
			t.Fatalf("after %s got %s, want %s", previous, got, tc.want)
		}
		previous = got
	}
}
