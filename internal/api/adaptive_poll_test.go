package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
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
