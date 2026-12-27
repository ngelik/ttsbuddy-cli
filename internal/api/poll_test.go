package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPollProgressContract(t *testing.T) {
	const accepted = `{"job_id":"same","success":true,"status":"processing","retry_after_seconds":5,"poll_interval_seconds":5,"progress":{"phase":"rendering","completed_parts":7,"total_parts":9}}`
	for _, tc := range []struct {
		name, from, to             string
		status                     int
		wantProgress, wantExplicit bool
	}{
		{"explicit", "rendering", "rendering", 202, true, true},
		{"legacy", `"poll_interval_seconds":5,`, "", 202, true, false},
		{"dispatch", "rendering", "dispatching", 202, true, true},
		{"assembly", `"rendering","completed_parts":7`, `"assembling","completed_parts":9`, 202, true, true},
		{"finalizing", `"rendering","completed_parts":7`, `"finalizing","completed_parts":9`, 202, true, true},
		{"minimum parts", `7,"total_parts":9`, `1,"total_parts":3`, 202, true, true},
		{"maximum parts", `7,"total_parts":9`, `4095,"total_parts":4096`, 202, true, true},
		{"short", `7,"total_parts":9`, `1,"total_parts":2`, 202, false, false},
		{"oversized", `"total_parts":9`, `"total_parts":4097`, 202, false, false},
		{"negative", `"completed_parts":7`, `"completed_parts":-1`, 202, false, false},
		{"past end", `"completed_parts":7`, `"completed_parts":10`, 202, false, false},
		{"missing count", `"completed_parts":7,`, "", 202, false, false},
		{"bad count", `"completed_parts":7`, `"completed_parts":"7"`, 202, false, false},
		{"fraction", `"completed_parts":7`, `"completed_parts":7.1`, 202, false, false},
		{"recovery", "rendering", "recovering", 202, false, false},
		{"unknown phase", "rendering", "unknown", 202, false, false},
		{"early assembly", "rendering", "assembling", 202, false, false},
		{"late render", `"completed_parts":7`, `"completed_parts":9`, 202, false, false},
		{"no minimum", `"retry_after_seconds":5,`, "", 202, true, false},
		{"zero minimum", `"retry_after_seconds":5`, `"retry_after_seconds":0`, 202, true, false},
		{"null minimum", `"retry_after_seconds":5`, `"retry_after_seconds":null`, 202, true, false},
		{"string minimum", `"retry_after_seconds":5`, `"retry_after_seconds":"5"`, 202, true, false},
		{"fractional minimum", `"retry_after_seconds":5`, `"retry_after_seconds":2.5`, 202, true, false},
		{"oversized minimum", `"retry_after_seconds":5`, `"retry_after_seconds":9223372037`, 202, true, false},
		{"zero interval", `"poll_interval_seconds":5`, `"poll_interval_seconds":0`, 202, true, false},
		{"invalid minimum", `"retry_after_seconds":5`, `"retry_after_seconds":-1`, 202, true, false},
		{"string", `"poll_interval_seconds":5`, `"poll_interval_seconds":"5"`, 202, true, false},
		{"null", `"poll_interval_seconds":5`, `"poll_interval_seconds":null`, 202, true, false},
		{"different interval", `"poll_interval_seconds":5`, `"poll_interval_seconds":1`, 202, true, false},
		{"wrong HTTP status", "rendering", "rendering", 200, false, false},
		{"unsuccessful", "true", "false", 202, false, false},
		{"terminal", "processing", "completed", 202, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(accepted, tc.from, tc.to, 1)
			r := &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}
			got, _, err := parseJobResponse(r, "same")
			if err != nil || got == nil || (got.Poll != nil) != tc.wantProgress || (got.Poll != nil && got.Poll.Explicit) != tc.wantExplicit {
				t.Fatalf("unexpected result %#v err %v", got, err)
			}
			encoded, err := json.Marshal(PublicTTSResponse(got))
			if err != nil || strings.Contains(string(encoded), "poll_interval") || strings.Contains(string(encoded), "completed_parts") {
				t.Fatalf("unexpected CLI JSON %s: %v", encoded, err)
			}
		})
	}
}

func TestJobPollFloor(t *testing.T) {
	for _, tc := range []struct {
		requested string
		status    int
		header    string
		want      int
	}{
		{"job", 202, "9", 9},
		{"job", 202, "2", 5},
		{"job", 202, "bad", 5},
		{"job", 429, "9", 9},
		{"job", 503, "9", 9},
		{"", 202, "9", 9},
		{"", 429, "9", 5}, // failed POST retains the established retry policy
	} {
		r := &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {tc.header}}, Body: io.NopCloser(strings.NewReader(`{"job_id":"job","status":"processing","retry_after_seconds":5}`))}
		got, _, err := parseJobResponse(r, tc.requested)
		if (err != nil) != (tc.status >= 400) || got == nil || got.RetryAfterSeconds == nil || *got.RetryAfterSeconds != tc.want {
			t.Fatalf("case %+v: response %#v, error %v", tc, got, err)
		}
	}
}

func TestSubmissionCannotOverridePollInterval(t *testing.T) {
	body := `{"job_id":"new","status":"processing","success":true,"poll_interval_seconds":5,"retry_after_seconds":2,"progress":{"phase":"rendering","message":"Processing audio","completed_parts":7,"total_parts":9}}`
	r := &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(body))}
	got, _, err := parseJobResponse(r, "")
	if err != nil || got.Poll != nil || got.Progress.Message != "Processing audio" || *got.RetryAfterSeconds != 2 {
		t.Fatalf("post response %#v err %v", got, err)
	}
}
