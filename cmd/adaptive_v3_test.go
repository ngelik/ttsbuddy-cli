package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

func TestAdaptiveV3Speak(t *testing.T) {
	const queued = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":%[1]d,"poll_interval_seconds":%[1]d,"polling_version":"adaptive-v3","progress":{"phase":"queued"}}`
	const near = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":%[1]d,"poll_interval_seconds":%[1]d,"polling_version":"adaptive-v3","progress":{"phase":"rendering","percent":0,"completed_parts":0,"total_parts":1}}`
	const complete = `{"success":true,"status":"completed","job_id":"task","audio_url":"https://www.ttsbuddy.com/sample.mp3"}`
	const ordinary = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":5,"progress":{"phase":"rendering","completed_parts":0,"total_parts":1}}`
	t.Setenv("TTSBUDDY_CONFIG_DIR", t.TempDir())
	t.Setenv("TTSBUDDY_DISABLE_ADAPTIVE_V3", "")
	t.Setenv("TTSBUDDY_REPLAY_ONLY", "")
	for _, tc := range []struct {
		name         string
		first, retry int
		gets         []int
	}{
		{"short", 2, 2, []int{2000, 4000}},
		{"phonon", 5, 3, []int{5000, 8000}},
		{"second rendering", 8, 3, []int{8000, 20000, 23000}},
		{"miss", 5, 3, []int{5000, 8000, 12500, 23750}},
		{"miss short", 2, 2, []int{2000, 4000, 7000, 14500}},
		{"miss throttled", 5, 3, []int{5000, 8000, 29000, 40250}},
		{"stale", 2, 2, []int{2000, 9001}},
		{"cooldown", 5, 3, []int{5000, 18000}},
		{"different count", 5, 3, []int{5000, 12500, 23750}},
		{"bad percent", 5, 2, []int{5000, 12500}},
		{"mismatch", 5, 3, []int{5000, 12500}},
		{"bad initial", 5, 3, []int{5000, 12500}},
		{"disabled", 5, 3, []int{5000, 12500}},
		{"cancel", 5, 3, []int{5000}},
		{"timeout", 5, 3, []int{5000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "disabled" {
				t.Setenv("TTSBUDDY_DISABLE_ADAPTIVE_V3", "1")
			}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				old, quiet, noDownload := http.DefaultTransport, flagQuiet, speakNoDownload
				defer func() { http.DefaultTransport, flagQuiet, speakNoDownload = old, quiet, noDownload }()
				flagQuiet, speakNoDownload = true, true
				posts, gets := 0, 0
				start := time.Now()
				http.DefaultTransport = pollTransport(func(r *http.Request) (*http.Response, error) {
					protocol, client := r.Header.Get("X-TTSBuddy-Polling"), r.Header.Get("X-TTSBuddy-Polling-Client")
					if r.Method == http.MethodPost {
						posts++
						if posts != 1 || r.Header.Get("Idempotency-Key") == "" || (tc.name == "disabled" && (protocol != "" || client != "")) || (tc.name != "disabled" && (protocol != "adaptive-v3" || client != "cli")) {
							t.Fatal("wrong POST")
						}
						body := fmt.Sprintf(queued, tc.first)
						if tc.name == "bad initial" {
							body = strings.Replace(body, `"poll_interval_seconds":5`, `"poll_interval_seconds":2`, 1)
						}
						return pollingResponse(202, body, ""), nil
					}
					if r.Method != http.MethodGet || r.URL.Query().Get("id") != "task" || gets >= len(tc.gets) || time.Since(start) != time.Duration(tc.gets[gets])*time.Millisecond {
						t.Fatalf("unexpected GET %d at %v", gets+1, time.Since(start))
					}
					gets++
					switch {
					case tc.name == "disabled" || tc.name == "bad initial":
						if protocol != "adaptive-v2" || client != "" {
							t.Fatal("lost previous protocol")
						}
					case gets > 2 && (strings.HasPrefix(tc.name, "miss") || tc.name == "different count"):
						if protocol != "" || client != "" {
							t.Fatal("budget exhausted")
						}
					default:
						if protocol != "adaptive-v3" || client != "cli" {
							t.Fatal("missing negotiation")
						}
					}
					if tc.name == "cancel" {
						cancel()
					} else if gets == len(tc.gets) && tc.name != "timeout" {
						return pollingResponse(200, complete, ""), nil
					}
					body, header := fmt.Sprintf(near, tc.retry), ""
					switch tc.name {
					case "cooldown":
						header = "13"
					case "stale":
						time.Sleep(2001 * time.Millisecond)
					case "second rendering":
						if gets == 1 {
							body = ordinary
						}
					case "different count":
						if gets == 1 {
							body = phononRendering
						}
					case "bad percent":
						body = strings.Replace(body, `"percent":0`, `"percent":99`, 1)
					case "mismatch":
						body = strings.Replace(body, `"poll_interval_seconds":3`, `"poll_interval_seconds":2`, 1)
					case "miss throttled":
						if gets == 2 {
							return pollingResponse(429, "unavailable", "21"), nil
						}
					}
					return pollingResponse(202, body, header), nil
				})
				timeout := "90s"
				if tc.name == "timeout" {
					timeout = "7s"
				}
				cfg := &config.ResolvedConfig{APIURL: config.DefaultAPIURL, APIKey: "ttsb_fixture", PollTimeout: timeout}
				err := submitSpeech(ctx, cfg, api.SpeakRequest{Text: "Example", Voice: "ru_f", Language: "ru", Speed: 1.2}, "ru", false)
				if posts != 1 || gets != len(tc.gets) {
					t.Fatalf("POSTs=%d GETs=%d error=%v", posts, gets, err)
				}
				var exit *exitError
				switch tc.name {
				case "cancel":
					if !errors.As(err, &exit) || exit.reason != "POLL_INTERRUPTED" {
						t.Fatalf("cancel: %+v", exit)
					}
				case "timeout":
					if !errors.As(err, &exit) || exit.reason != "POLL_TIMEOUT" {
						t.Fatalf("timeout: %+v", exit)
					}
				default:
					if err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}
