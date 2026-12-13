package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

func TestRejectInconsistentJobStatus(t *testing.T) {
	const requested = "original-job"
	for _, tc := range []struct {
		name  string
		args  []string
		reply string
	}{
		{"status", []string{"status", requested, "--json"}, "completed"},
		{"human", []string{"status", requested}, "completed"},
		{"watch", []string{"status", requested, "--watch", "--json"}, "processing"},
		{"file", []string{"download", requested, "--json"}, "completed"},
		{"missing", []string{"download", requested, "--json"}, "missing"},
		{"stdout", []string{"download", requested, "-o", "-"}, "completed"},
		{"poll target", []string{"download", requested, "--json"}, "processing"},
		{"speak", []string{"speak", "hello", "--json"}, "completed"},
		{"web", []string{"web", "https://example.com/article", "--no-download", "--json"}, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, dir := t.TempDir(), t.TempDir()
			dest := filepath.Join(dir, "out.mp3")
			if err := os.WriteFile(dest, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}

			var posts, gets, audio atomic.Int32
			server := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/other.mp3" {
					audio.Add(1)
					mockAudioHandler().ServeHTTP(w, r)
					return
				}
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(http.StatusAccepted)
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": "processing", "job_id": requested, "retry_after_seconds": 0})
					return
				}
				if gets.Add(1) != 1 || r.URL.Query().Get("id") != requested {
					http.NotFound(w, r)
					return
				}
				response := map[string]any{"success": true, "status": "completed", "job_id": "other-job", "audio_url": "http://" + r.Host + "/other.mp3"}
				switch tc.reply {
				case "missing":
					delete(response, "job_id")
				case "processing":
					response["status"] = "processing"
					response["retry_after_seconds"] = 0
					delete(response, "audio_url")
					w.WriteHeader(http.StatusAccepted)
				}
				_ = json.NewEncoder(w).Encode(response)
			}))
			env := append(envForTest(home, server, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1", "TTSBUDDY_TIMEOUT=3s")
			args := tc.args
			if args[0] == "speak" || (args[0] == "download" && !slices.Contains(args, "-o")) {
				args = append(args, "-o", dest)
			}
			r := runCLI(t, env, args...)
			assertExitCode(t, r, 1)
			assertNotContains(t, r.Stdout+r.Stderr, "other-job", "output")
			assertNotContains(t, r.Stdout+r.Stderr, "other.mp3", "output")
			if slices.Contains(args, "--json") {
				var failure api.CLIError
				if err := json.Unmarshal([]byte(r.Stdout), &failure); err != nil {
					t.Fatal(err)
				}
				e := failure.Error
				wantAction := actionStatus
				if args[0] == "download" {
					wantAction = actionDownload
				}
				if failure.Success || e.Reason != "INVALID_RESPONSE" || e.Retryable ||
					e.Action == nil || e.Action.Type != wantAction || !slices.Contains(e.Action.Argv, requested) {
					t.Errorf("expected non-retryable error with original job action, got %s", r.Stdout)
				}
			} else if r.Stdout != "" {
				t.Errorf("unexpected stdout %q", r.Stdout)
			}
			var wantPosts int32
			if args[0] == "speak" || args[0] == "web" {
				wantPosts = 1
			}
			if posts.Load() != wantPosts || gets.Load() != 1 || audio.Load() != 0 {
				t.Errorf("unexpected requests: POST=%d GET=%d audio=%d", posts.Load(), gets.Load(), audio.Load())
			}
			if data, err := os.ReadFile(dest); err != nil || string(data) != "original" {
				t.Errorf("destination changed: %q, %v", data, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Errorf("unexpected output files: %v, %v", entries, err)
			}
		})
	}
}
