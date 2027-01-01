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

type pollTransport func(*http.Request) (*http.Response, error)

func (rt pollTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestPollingClock(t *testing.T) {
	const early = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":5,"progress":{"phase":"rendering","completed_parts":3,"total_parts":9}}`
	const late = `{"success":true,"status":"processing","job_id":"task","retry_after_seconds":5,"progress":{"phase":"rendering","completed_parts":7,"total_parts":9}}`
	fast := strings.Replace(late, `"progress"`, `"poll_interval_seconds":5,"progress"`, 1)
	const completed = `{"success":true,"status":"completed","job_id":"task"}`
	for _, tc := range []struct {
		name    string
		second  string
		header  string
		thirdAt time.Duration
	}{
		{"old server", late, "", 23750 * time.Millisecond},
		{"explicit interval", fast, "", 17500 * time.Millisecond},
		{"header floor", fast, "12", 24500 * time.Millisecond},
		{"body floor", strings.Replace(fast, `"retry_after_seconds":5`, `"retry_after_seconds":9`, 1), "7", 21500 * time.Millisecond},
		{"zero interval", strings.Replace(fast, `"poll_interval_seconds":5`, `"poll_interval_seconds":0`, 1), "", 23750 * time.Millisecond},
		{"missing minimum", strings.Replace(fast, `"retry_after_seconds":5,`, "", 1), "5", 23750 * time.Millisecond},
		{"zero minimum", strings.Replace(fast, `"retry_after_seconds":5`, `"retry_after_seconds":0`, 1), "5", 23750 * time.Millisecond},
		{"malformed minimum", strings.Replace(fast, `"retry_after_seconds":5`, `"retry_after_seconds":"5"`, 1), "5", 23750 * time.Millisecond},
		{"null minimum", strings.Replace(fast, `"retry_after_seconds":5`, `"retry_after_seconds":null`, 1), "5", 23750 * time.Millisecond},
		{"changed count", strings.Replace(fast, `"total_parts":9`, `"total_parts":8`, 1), "", 23750 * time.Millisecond},
		{"too early", strings.Replace(fast, `"completed_parts":7`, `"completed_parts":6`, 1), "", 23750 * time.Millisecond},
		{"malformed target", strings.Replace(fast, `"poll_interval_seconds":5`, `"poll_interval_seconds":"5"`, 1), "", 23750 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				oldTransport, oldQuiet := http.DefaultTransport, flagQuiet
				defer func() { http.DefaultTransport, flagQuiet = oldTransport, oldQuiet }()
				flagQuiet = true
				start := time.Now()
				calls := 0
				http.DefaultTransport = pollTransport(func(r *http.Request) (*http.Response, error) {
					if r.Method != http.MethodGet || r.URL.Query().Get("id") != "task" || calls >= 3 {
						t.Fatal("unexpected request")
					}
					if want := []time.Duration{5 * time.Second, 12500 * time.Millisecond, tc.thirdAt}[calls]; time.Since(start) != want {
						t.Fatalf("GET %d at %v, want %v", calls+1, time.Since(start), want)
					}
					resp := &http.Response{StatusCode: 202, Header: make(http.Header), Body: io.NopCloser(strings.NewReader([]string{early, tc.second, completed}[calls]))}
					calls++
					if calls == 2 && tc.header != "" {
						resp.Header.Set("Retry-After", tc.header)
					}
					if calls == 3 {
						resp.StatusCode = 200
					}
					return resp, nil
				})
				client := api.NewClient("https://fixture.invalid/v1/agent-tts", "test", "test")
				initial := 5
				finished := false
				err := pollUntilComplete(t.Context(), client, "task", &initial, &config.ResolvedConfig{PollTimeout: "30s"}, func(done *api.TTSResponse) error {
					finished = done.Status == "completed"
					return nil
				}, statusAction, pollWindow{})
				if err != nil || !finished || calls != 3 {
					t.Fatalf("finished=%t calls=%d err=%v", finished, calls, err)
				}
			})
		})
	}
}

func TestPollHighWaterMark(t *testing.T) {
	var w pollWindow
	five := 5
	for _, tc := range []struct {
		completed int
		explicit  bool
		want      time.Duration
	}{
		{7, false, 11250 * time.Millisecond},
		{7, true, 11250 * time.Millisecond},
		{8, true, 5 * time.Second},
		{7, true, 11250 * time.Millisecond},
		{8, true, 11250 * time.Millisecond},
		{9, true, 5 * time.Second},
		{9, true, 11250 * time.Millisecond},
	} {
		response := &api.TTSResponse{RetryAfterSeconds: &five, Poll: &api.PollProgress{Completed: tc.completed, Total: 9, Explicit: tc.explicit}}
		if got, _ := w.next(7500*time.Millisecond, response); got != tc.want {
			t.Fatalf("at %+v delay %s", tc, got)
		}
	}
}
