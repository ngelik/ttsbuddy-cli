package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

func TestProductionCatalogDiscovery(t *testing.T) {
	legacy, err := json.Marshal(curatedNonRussianVoices())
	if err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	for _, tc := range []struct {
		name              string
		status            int
		contentType, body string
		calls             int
		valid             bool
	}{
		{"server ignores new view", 200, "application/json", string(legacy), 1, true},
		{"before rollout", 404, "text/plain", "not found", 2, true},
		{"method unsupported", 405, "text/plain", "method not allowed", 2, true},
		{"SPA", 200, "text/html; charset=utf-8", "<html>", 2, true},
		{"invalid", 200, "application/json", "{}", 1, false},
		{"unavailable", 503, "application/json", "{}", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			http.DefaultTransport = ticketRoundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				target, status, mime, body := "https://www.ttsbuddy.com/api/v2/voices?view=hosted-v2", tc.status, tc.contentType, tc.body
				if calls == 2 {
					target, status, mime, body = config.DefaultTTSAPIBaseURL+"/api/v1/voices", 200, "application/json", string(legacy)
				}
				if req.URL.String() != target || req.Method != http.MethodGet || req.Header.Get("Authorization") != "" {
					t.Fatalf("bad public discovery request %s %s", req.Method, req.URL)
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {mime}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			catalog, err := NewClient("", "fake", "dev").FetchHostedCatalog(context.Background(), config.DefaultTTSAPIBaseURL)
			if (err == nil) != tc.valid || calls != tc.calls || (err == nil && len(catalog.Voices) != 311) {
				t.Fatalf("unexpected catalog result: %v calls=%d", err, calls)
			}
		})
	}
}
