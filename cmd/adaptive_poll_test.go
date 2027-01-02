package cmd

import (
	"fmt"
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
	phononHint      = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":2,"poll_interval_seconds":2,"polling_version":"adaptive-v2","progress":{"phase":"assembling","percent":99,"completed_parts":2,"total_parts":2}}`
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
		{"legacy", strings.Replace(phononHint, "adaptive-v2", "assembly-v1", 1), 200, "", 250, 0, 0},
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
		{"no version", phononRendering, strings.Replace(phononHint, `"polling_version":"adaptive-v2",`, "", 1), "", true, 23750},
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
					checkCapability(t, r, tc.fresh && (i < 2 || tc.name != "different total" && tc.name != "server cooldown"))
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
		expected = "adaptive-v2"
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
	}, statusAction, pollWindow{adaptive: adaptive})
	if err != nil || finished != 1 {
		t.Fatalf("finished=%d err=%v", finished, err)
	}
}

func TestAdaptiveV2MeasuredWindow(t *testing.T) {
	for _, tc := range []struct {
		name, phase                           string
		done, total, percent, latency, second int
		early                                 bool
	}{
		{"single", "assembling", 1, 1, 99, 500, 7500, true},
		{"pair", "finalizing", 2, 2, 99, 100, 7100, true},
		{"document", "finalizing", 4096, 4096, 99, 500, 7500, true},
		{"render single", "rendering", 0, 1, 0, 500, 7500, true},
		{"render two", "rendering", 0, 2, 0, 500, 13000, false},
		{"render last", "rendering", 1, 2, 50, 500, 7500, true},
		{"measured render", "rendering", 1, 2, 50, 1092, 8092, true},
		{"no space", "rendering", 1, 2, 50, 1501, 14001, false},
		{"long render", "rendering", 2, 3, 65, 250, 12750, false},
		{"wrong phase", "queued", 0, 1, 0, 250, 12750, false},
		{"oversized", "finalizing", 4097, 4097, 99, 250, 12750, false},
		{"bad percent", "rendering", 1, 2, 99, 250, 12750, false},
		{"incomplete", "assembling", 1, 2, 99, 250, 12750, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				hint := fmt.Sprintf(`{"success":true,"status":"processing","job_id":"task","retry_after_seconds":2,"poll_interval_seconds":2,"polling_version":"adaptive-v2","progress":{"phase":"%s","percent":%d,"completed_parts":%d,"total_parts":%d}}`, tc.phase, tc.percent, tc.done, tc.total)
				waits := []int{5000, tc.second}
				if tc.early {
					waits = append(waits, 12500+tc.latency, 23750+tc.latency)
				}
				i := 0
				runPhononPolling(t, true, func(r *http.Request) (*http.Response, error) {
					if i >= len(waits) || time.Since(start) != time.Duration(waits[i])*time.Millisecond {
						t.Fatalf("GET %d at %v expected %v", i+1, time.Since(start), waits)
					}
					checkCapability(t, r, i == 0 || !tc.early || (i == 1 && tc.phase == "rendering"))
					i++
					if i == len(waits) {
						return pollingResponse(200, phononDone, ""), nil
					}
					if i <= 2 {
						time.Sleep(time.Duration(tc.latency) * time.Millisecond)
					}
					return pollingResponse(202, hint, ""), nil
				})
			})
		})
	}
}

func TestAdaptiveV2RenderingMiss(t *testing.T) {
	const cue = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":2,"poll_interval_seconds":2,"polling_version":"adaptive-v2","progress":{"phase":"rendering","percent":50,"completed_parts":1,"total_parts":2}}`
	for _, tc := range []struct {
		name, second, header string
		code, thirdMS        int
	}{
		{"unchanged", cue, "", 202, 13500},
		{"final stage", phononHint, "", 202, 13500},
		{"ordinary floor", phononRendering, "", 202, 14000},
		{"longer HTTP floor", cue, "8", 202, 17000},
		{"throttled", `{"success":false,"error":{"message":"temporary","code":"UNAVAILABLE"},"retry_after_seconds":21}`, "17", 429, 30000},
		{"gateway", "bad gateway", "", 502, 14000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				calls := 0
				runPhononPolling(t, true, func(r *http.Request) (*http.Response, error) {
					checkCapability(t, r, calls < 2)
					if calls >= 3 || time.Since(start) != time.Duration([]int{5000, 8000, tc.thirdMS}[calls])*time.Millisecond {
						t.Fatalf("GET %d at %v", calls+1, time.Since(start))
					}
					calls++
					if calls == 3 {
						return pollingResponse(200, phononDone, ""), nil
					}
					time.Sleep(time.Second)
					if calls == 1 {
						return pollingResponse(202, cue, ""), nil
					}
					return pollingResponse(tc.code, tc.second, tc.header), nil
				})
			})
		})
	}
}
