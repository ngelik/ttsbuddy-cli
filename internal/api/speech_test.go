package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSpeechIdentity(t *testing.T) {
	seen := map[string]bool{}
	var zero float64
	for _, s := range []SpeechOptions{
		{Delivery: "plain"}, {Delivery: "auto"}, {Delivery: "poetry"}, {Delivery: "dialogue"},
		{InputFormat: "text"}, {InputFormat: "ssml"},
		{Prosody: &RecordingProsody{PitchSemitones: &zero}}, {Prosody: &RecordingProsody{PitchRange: &zero}},
		{SpeechEdits: []map[string]any{{"a": 1}, {"b": 2}}}, {SpeechEdits: []map[string]any{{"b": 2}, {"a": 1}}},
	} {
		req := SpeakRequest{SpeechOptions: s, Text: "Test", Language: "en", Speed: 1.2}
		key, err := GenerateFromSpeech(req)
		if err != nil || seen[key] || key == GenerateFromContent("Test", "", 1.2, "en") {
			t.Fatalf("unexpected identity %q", key)
		}
		seen[key] = true
		req.ClientContext = &ClientContext{Version: "new"}
		if k, _ := GenerateFromSpeech(req); k != key {
			t.Fatal("client version changed intent")
		}
	}
}
func TestMalformedSpeechHints(t *testing.T) {
	for _, bad := range []string{`"secret"`, `{"profile":"english_speech","preparation":"prepared","discovery":"secret"}`, `{"profile":"english_speech","preparation":"prepared","prepared":{"read_as":-1}}`} {
		var out TTSResponse
		if err := decodeTTSResponse([]byte(`{"job_id":"old","meta":{"request_id":"known","speech_controls":`+bad+`}}`), 202, &out); err != nil || out.JobID != "old" || out.Meta.RequestID != "known" || out.Meta.SpeechControls != nil {
			t.Fatalf("invalid hint affected recovery %+v", out)
		}
	}
	catalog, err := ParseHostedCatalog(json.RawMessage(`{"schema_version":1,"catalog_revision":"` + strings.Repeat("a", 64) + `","total_count":1,"language_defaults":{"en":"nano:af_heart"},"voices":[{"code":"nano:af_heart","language_code":"en","locale_code":"en-us","language":"English","gender":"female","name":"Heart","engine":"nano","speech_controls":"bad"}]}`))
	if err != nil || catalog.Voices[0].SpeechControls != nil {
		t.Fatal("optional metadata broke voice discovery")
	}
}

func TestReleaseGuard(t *testing.T) {
	for _, tc := range []struct {
		mode, limit, key, method, header, value string
		ack                                     bool
	}{
		{"true", "", "accept-test-one", "PUT", "X-TTSBuddy-Replay-Only", "true", true},
		{"true", "", "accept-test-one", "PUT", "X-TTSBuddy-Replay-Only", "true", false},
		{"", "0.2", "accept-test-one", "POST", "X-TTSBuddy-Max-Minutes", "0.2", true},
		{"", "1.5", "accept-test-one", "POST", "X-TTSBuddy-Max-Minutes", "1.5", false},
		{"true", "", "unrelated", "", "", "", false},
		{"", "5", "accept-test-one", "", "", "", false},
	} {
		t.Setenv("TTSBUDDY_REPLAY_ONLY", tc.mode)
		t.Setenv("TTSBUDDY_ACCEPTANCE_MAX_MINUTES", tc.limit)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != tc.method || r.Header.Get(tc.header) != tc.value || r.Header.Get("Idempotency-Key") != tc.key {
				t.Error("unguarded acceptance request")
			}
			if tc.ack {
				w.Header().Set(tc.header, "supported")
			}
			_, _ = w.Write([]byte(`{"success":true,"status":"completed","job_id":"test-job"}`))
		}))
		_, _, err := NewClient(server.URL, "token", "dev").Speak(context.Background(), SpeakRequest{Text: "test"}, tc.key)
		server.Close()
		if tc.method == "" && !errors.Is(err, ErrJobEndpoint) || tc.method != "" && !tc.ack && !errors.Is(err, ErrJobIdentity) || tc.ack && err != nil {
			t.Fatalf("guard %+v err=%v", tc, err)
		}
	}
}
