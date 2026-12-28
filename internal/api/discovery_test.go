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
	public := `{"schema_version":1,"catalog_revision":"` + strings.Repeat("a", 64) + `","total_count":1,
		"language_defaults":{"ga":"voice:ga-ie-aoife"},"locale_defaults":{"ga-ie":"voice:ga-ie-aoife"},
		"languages":["Irish"],"quality_grades":[],"supported_language_codes":["ga"],"future":true,
		"voices":[{"code":"voice:ga-ie-aoife","name":"Aoife","gender":"female","language":"Irish","language_code":"ga",
		"locale_code":"ga-ie","engine":"hosted","is_premium":false,"preview_url":null}]}`
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	for _, tc := range []struct {
		name              string
		status            int
		contentType, body string
		valid             bool
	}{
		{"current V1", 200, "application/json; charset=utf-8", public, true},
		{"legacy", 200, "application/json", string(legacy), false},
		{"missing defaults", 200, "application/json", strings.Replace(public, "locale_defaults", "missing", 1), false},
		{"wrong language list", 200, "application/json", strings.Replace(public, `["ga"]`, `["es"]`, 1), false},
		{"missing route", 404, "text/plain", "not found", false},
		{"unsupported method", 405, "text/plain", "method not allowed", false},
		{"redirect", 307, "text/plain", "redirect", false},
		{"SPA", 200, "text/html; charset=utf-8", "<html>", false},
		{"incorrect content type", 200, "text/plain", public, false},
		{"invalid", 200, "application/json", "{}", false},
		{"unavailable", 503, "application/json", "{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			http.DefaultTransport = ticketRoundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://www.ttsbuddy.com/api/v1/voices" || req.Method != http.MethodGet ||
					req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
					t.Fatalf("bad public discovery request %s %s", req.Method, req.URL)
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{
					"Content-Type": {tc.contentType}, "Location": {"https://example.org/fallback"},
				}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			client := NewClient("", "fake", "dev")
			catalog, err := client.FetchHostedCatalog(context.Background(), config.DefaultTTSAPIBaseURL)
			if (err == nil) != tc.valid || calls != 1 {
				t.Fatalf("unexpected catalog result: %v calls=%d", err, calls)
			}
			if tc.valid {
				choice, ok := catalog.DefaultForLanguage("GA_ie")
				if !ok || choice.ID != "voice:ga-ie-aoife" || catalog.SubmissionVoiceID(choice.ID) != choice.ID {
					t.Fatalf("unexpected Irish selection: %+v", choice)
				}
				if voices, err := client.FetchVoices(context.Background(), config.DefaultTTSAPIBaseURL+"/"); err != nil || len(voices) != 1 || voices[0].ID != choice.ID || calls != 2 {
					t.Fatalf("unexpected doctor discovery: %+v %v", voices, err)
				}
			}
		})
	}
}
