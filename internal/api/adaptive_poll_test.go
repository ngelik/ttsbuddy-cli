package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// Synchronized with packages/shared/src/tts/adaptive-polling.fixture.json in
// the API repository. Marshal raw fields so malformed JSON types survive.
func TestPhononPollingFixtures(t *testing.T) {
	fixtures, err := os.ReadFile("testdata/adaptive-polling.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]any
	if err := json.Unmarshal(fixtures, &cases); err != nil || len(cases) == 0 {
		t.Fatal("invalid shared fixtures", err)
	}
	for _, tc := range cases {
		t.Run(tc["name"].(string), func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"job_id": "job", "success": true, "status": "processing",
				"retry_after_seconds": tc["retry_after_seconds"], "poll_interval_seconds": tc["poll_interval_seconds"],
				"progress": map[string]any{"phase": tc["phase"], "percent": tc["percent"], "completed_parts": tc["completed_parts"], "total_parts": tc["total_parts"]},
			})
			if err != nil {
				t.Fatal(err)
			}
			r := &http.Response{StatusCode: http.StatusAccepted, Body: io.NopCloser(strings.NewReader(string(body)))}
			got, _, err := parseJobResponse(r, "job")
			if err != nil || got == nil {
				t.Fatalf("invalid accepted job: %v", err)
			}
			hint := got.Poll != nil && got.Poll.Total == 2 && got.Poll.Explicit
			if hint != tc["eligible"] {
				t.Fatalf("hint=%v want %v", hint, tc["eligible"])
			}
			encoded, err := json.Marshal(PublicTTSResponse(got))
			if err != nil || strings.Contains(string(encoded), "poll_interval") || strings.Contains(string(encoded), "completed_parts") || strings.Contains(string(encoded), "Poll") {
				t.Fatalf("internal metadata leaked: %s, %v", encoded, err)
			}
		})
	}
}

func TestAdaptiveV2OptionalFields(t *testing.T) {
	const hint = `{"job_id":"job","success":true,"status":"processing","retry_after_seconds":2,"poll_interval_seconds":2,"polling_version":"adaptive-v2","progress":{"phase":"rendering","percent":50,"completed_parts":1,"total_parts":2}}`
	for _, tc := range []struct{ old, new string }{
		{"adaptive-v2", "adaptive-v3"}, {`"adaptive-v2"`, "null"}, {`"adaptive-v2"`, "false"}, {`"polling_version":"adaptive-v2",`, ""},
		{`"percent":50`, `"percent":"45"`}, {`"percent":50`, `"percent":null`}, {`"percent":50`, `"percent":-1`},
		{`"completed_parts":1`, `"completed_parts":"1"`}, {`"completed_parts":1`, `"completed_parts":2`},
		{`"poll_interval_seconds":2`, `"poll_interval_seconds":5`}, {`"retry_after_seconds":2`, `"retry_after_seconds":"2"`},
		{"adaptive-v2", "adaptive-v2"},
	} {
		body := strings.Replace(hint, tc.old, tc.new, 1)
		r := &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(body))}
		got, _, err := parseJobResponse(r, "job")
		if err != nil || got == nil || (got.Poll != nil && got.Poll.AdaptiveV2) != (tc.old == tc.new) {
			t.Fatalf("unexpected result %+v err=%v for %+v", got, err, tc)
		}
		out, err := json.Marshal(PublicTTSResponse(got))
		if err != nil || strings.Contains(string(out), "polling_version") || strings.Contains(string(out), "adaptive-v2") {
			t.Fatalf("leaked private scheduling data: %s, %v", out, err)
		}
	}
}

func TestAdaptiveV3Cooldown(t *testing.T) {
	const queued = `"phase":"queued"`
	const active = `"phase":"rendering","percent":0,"completed_parts":0,"total_parts":1`
	for _, tc := range []struct {
		name, id, minimum, interval, header string
		status, want                        int
	}{
		{"post mismatched", "", "2", "30", "", 202, 30},
		{"get mismatched", "job", "2", "30", "", 202, 30},
		{"get opposite", "job", "30", "2", "", 202, 30},
		{"get header", "job", "2", "30", "42", 202, 42},
		{"post header", "", "2", "30", "39", 202, 39},
		{"malformed minimum", "job", `"2"`, "30", "", 202, 30},
		{"malformed interval", "", "2", "null", "", 202, 5},
		{"malformed header", "job", "2", "2", "later", 202, 5},
		{"malformed post header", "", "3", "3", "later", 202, 5},
		{"throttled", "job", "2", "30", "19", 429, 30},
		{"throttled longer header", "job", "2", "30", "42", 429, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			progress := active
			if tc.id == "" {
				progress = queued
			}
			body := `{"job_id":"job","success":true,"status":"processing","retry_after_seconds":` + tc.minimum + `,"poll_interval_seconds":` + tc.interval + `,"polling_version":"adaptive-v3","progress":{` + progress + `}}`
			r := &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
			if tc.header != "" {
				r.Header.Set("Retry-After", tc.header)
			}
			got, _, err := parseJobResponse(r, tc.id)
			if (err != nil) != (tc.status >= 400) || got == nil || got.PollV3 || got.Poll != nil || got.RetryAfterSeconds == nil || *got.RetryAfterSeconds != tc.want {
				t.Fatalf("invalid cooldown or unverified acceleration: %+v, err=%v", got, err)
			}
		})
	}
}

func TestAdaptiveV3ThrottledSubmission(t *testing.T) {
	t.Setenv("TTSBUDDY_DISABLE_ADAPTIVE_V3", "")
	t.Setenv("TTSBUDDY_REPLAY_ONLY", "")
	t.Setenv("TTSBUDDY_ACCEPTANCE_MAX_MINUTES", "")
	for _, tc := range []struct {
		name    string
		headers []string
		want    int
	}{
		{"invalid", []string{"later"}, 5},
		{"multiple", []string{"2", "32", "14"}, 32},
		{"mixed", []string{"later", "41"}, 41},
		{"invalid after larger", []string{"42", "later"}, 42},
		{"short", []string{"1", "2"}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(config.DefaultAPIURL, "fixture", "test")
			c.httpClient.Transport = ticketRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != "POST" || r.Header.Get("X-TTSBuddy-Polling") != "adaptive-v3" {
					t.Fatal("missing negotiation")
				}
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": tc.headers}, Body: io.NopCloser(strings.NewReader(`{"success":false,"error":{"code":"RATE_LIMITED"},"retry_after_seconds":2}`))}, nil
			})
			got, code, err := c.Speak(t.Context(), SpeakRequest{Text: "fixture"}, "fixture")
			var failure *APIResponseError
			if code != 429 || !errors.As(err, &failure) || got == nil || got.RetryAfterSeconds == nil || *got.RetryAfterSeconds != tc.want || failure.Response.RetryAfterSeconds != got.RetryAfterSeconds {
				t.Fatalf("missing or inconsistent cooldown: %+v, err=%v", got, err)
			}
		})
	}
}
