package cmd

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

const (
	phononRendering = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":5,"progress":{"phase":"rendering","completed_parts":1,"total_parts":2}}`
	phononHint      = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":2,"poll_interval_seconds":2,"progress":{"phase":"assembling","percent":99,"completed_parts":2,"total_parts":2}}`
	phononDone      = `{"success":true,"status":"completed","job_id":"task"}`
)

func TestAdaptivePollingDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		secondary                    string
		earlyStatus                  int
		header                       string
		elapsedMS, fourthMS, fifthMS int
	}{
		{"hit", phononHint, 200, "", 250, 0, 0},
		{"finalizing", strings.Replace(phononHint, "assembling", "finalizing", 1), 200, "", 500, 0, 0},
		{"repeated", phononHint, 202, "", 1000, 23750, 38750},
		{"slow", phononHint, 202, "5", 6000, 25500, 40500},
		{"cooldown", phononHint, 429, "21", 500, 36000, 51000},
		{"server", phononHint, 500, "", 1000, 23750, 38750},
		{"gateway", phononHint, 502, "", 2000, 23750, 38750},
		{"overloaded", phononHint, 503, "9", 2000, 25500, 40500},
		{"timeout", phononHint, 504, "", 3000, 23750, 38750},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				waits := []int{5000, 12500, 14500}
				if tc.fourthMS > 0 {
					waits = append(waits, tc.fourthMS, tc.fifthMS)
				}
				i := 0
				runPhononPolling(t, true, func(r *http.Request) (*http.Response, error) {
					if i >= len(waits) || time.Since(start) != time.Duration(waits[i])*time.Millisecond {
						t.Fatalf("GET %d at %v expected %v", i+1, time.Since(start), waits)
					}
					checkCapability(t, r, i < 2)
					status, body, header := 202, phononRendering, ""
					switch i {
					case 1:
						body = tc.secondary
					case 2:
						time.Sleep(time.Duration(tc.elapsedMS) * time.Millisecond)
						status, header = tc.earlyStatus, tc.header
						body = phononHint
						if status >= 400 {
							body = `{"success":false,"error":{"message":"temporary","code":"UNAVAILABLE"}}`
						}
					}
					i++
					if i == len(waits) {
						status, body = 200, phononDone
					}
					return pollingResponse(status, body, header), nil
				})
				if i != len(waits) {
					t.Fatalf("GETs %d", i)
				}
			})
		})
	}
}

func TestAdaptivePollingIgnored(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, header string
		fresh                       bool
		thirdMS                     int
	}{
		{"first check", phononHint, phononHint, "", true, 23750},
		{"resume", phononRendering, phononHint, "", false, 23750},
		{"missing hint", phononRendering, phononRendering, "", true, 23750},
		{"server cooldown", phononRendering, phononHint, "14", true, 26500},
		{"different total", strings.Replace(phononRendering, `"total_parts":2`, `"total_parts":1`, 1), phononHint, "", true, 23750},
		{"malformed percent", phononRendering, strings.Replace(phononHint, `"percent":99`, `"percent":"99"`, 1), "", true, 23750},
		{"malformed phase", phononRendering, strings.Replace(phononHint, `"assembling"`, `false`, 1), "", true, 23750},
		{"malformed count", phononRendering, strings.Replace(phononHint, `"completed_parts":2`, `"completed_parts":"2"`, 1), "", true, 23750},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				i := 0
				runPhononPolling(t, tc.fresh, func(r *http.Request) (*http.Response, error) {
					if i > 2 {
						t.Fatal("unexpected extra GET")
					}
					checkCapability(t, r, tc.fresh && (i == 0 || tc.name != "different total" && tc.name != "first check" && (tc.name != "server cooldown" || i < 2)))
					i++
					switch i {
					case 1:
						return pollingResponse(202, tc.first, ""), nil
					case 2:
						return pollingResponse(202, tc.second, tc.header), nil
					}
					if time.Since(start) != time.Duration(tc.thirdMS)*time.Millisecond {
						t.Fatalf("unexpected ordinary wait %v", time.Since(start))
					}
					return pollingResponse(200, phononDone, ""), nil
				})
			})
		})
	}
}

func checkCapability(t *testing.T, r *http.Request, enabled bool) {
	t.Helper()
	expected := ""
	if enabled {
		expected = "assembly-v1"
	}
	if r.Method != http.MethodGet || r.URL.Query().Get("id") != "task" || r.Header.Get("X-TTSBuddy-Polling") != expected {
		t.Fatal("unexpected operation or polling capability")
	}
}

func pollingResponse(code int, body, header string) *http.Response {
	resp := &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
	if header != "" {
		resp.Header.Set("Retry-After", header)
	}
	return resp
}

func runPhononPolling(t *testing.T, adaptive bool, transport pollTransport) {
	t.Helper()
	oldTransport, oldQuiet := http.DefaultTransport, flagQuiet
	defer func() { http.DefaultTransport, flagQuiet = oldTransport, oldQuiet }()
	http.DefaultTransport, flagQuiet = transport, true
	initial := 5
	finished := 0
	client := api.NewClient("https://fixture.invalid/v1/agent-tts", "test", "test")
	err := pollUntilComplete(t.Context(), client, "task", &initial, &config.ResolvedConfig{PollTimeout: "90s"}, func(done *api.TTSResponse) error {
		if done.JobID != "task" || done.Status != "completed" {
			t.Fatal("unverified completion")
		}
		finished++
		return nil
	}, statusAction, adaptive)
	if err != nil || finished != 1 {
		t.Fatalf("finished=%d err=%v", finished, err)
	}
}
