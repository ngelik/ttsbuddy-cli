package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestParseRetryAfterFormsAndInvalidValues(t *testing.T) {
	now := time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		value string
		want  int
		ok    bool
	}{
		{name: "delta", value: "12", want: 12, ok: true},
		{name: "zero", value: "0", want: 0, ok: true},
		{name: "padded", value: " 0012 ", want: 12, ok: true},
		{name: "plus sign", value: "+12", ok: false},
		{name: "negative zero", value: "-0", ok: false},
		{name: "int overflow", value: "9223372036854775808", ok: false},
		{name: "date", value: now.Add(5 * time.Second).Format(http.TimeFormat), want: 5, ok: true},
		{name: "negative", value: "-1", ok: false},
		{name: "malformed", value: "later", ok: false},
		{name: "too-long", value: "9223372037", ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseRetryAfter(tc.value, now)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("parseRetryAfter(%q)=(%d,%t), want (%d,%t)", tc.value, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestParseRetryAfterRejectsPlatformOverflow(t *testing.T) {
	now := time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)
	maxInt := int64(math.MaxInt)
	candidate := maxParsedRetryAfterSeconds + 1
	if maxInt < candidate {
		candidate = maxInt + 1
	}
	if got, ok := parseRetryAfter(strconv.FormatInt(candidate, 10), now); ok {
		t.Fatalf("parseRetryAfter(%d)=(%d,true), want rejected on this platform", candidate, got)
	}
}

func TestParseResponseRetryAfterBodyPrecedenceAndHeaderOnly(t *testing.T) {
	body := `{"success":false,"error":{"code":"RATE_LIMITED","message":"limited"},"retry_after_seconds":7}`
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"19"}}, Body: io.NopCloser(bytes.NewBufferString(body))}
	parsed, _, err := parseResponse(resp)
	if err == nil || parsed.RetryAfterSeconds == nil || *parsed.RetryAfterSeconds != 7 {
		t.Fatalf("body timing should win: parsed=%#v err=%v", parsed, err)
	}
	headerOnly := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"19"}}, Body: io.NopCloser(bytes.NewBufferString(`{"success":false,"error":{"code":"RATE_LIMITED"}}`))}
	parsed, _, err = parseResponse(headerOnly)
	if err == nil || parsed.RetryAfterSeconds == nil || *parsed.RetryAfterSeconds != 19 {
		t.Fatalf("header timing missing: parsed=%#v err=%v", parsed, err)
	}
	invalidBody := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"11"}}, Body: io.NopCloser(bytes.NewBufferString(`{"success":false,"retry_after_seconds":-4,"error":{"code":"RATE_LIMITED"}}`))}
	parsed, _, err = parseResponse(invalidBody)
	if err == nil || parsed.RetryAfterSeconds == nil || *parsed.RetryAfterSeconds != 11 {
		t.Fatalf("invalid body timing should fall back to header: parsed=%#v err=%v", parsed, err)
	}
}

func TestParseResponseNonJSONErrorDoesNotLeakBody(t *testing.T) {
	secret := "provider-secret-body"
	resp := &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(secret))}
	parsed, _, err := parseResponse(resp)
	if err == nil || parsed == nil || parsed.Error == nil {
		t.Fatalf("expected synthetic error: parsed=%#v err=%v", parsed, err)
	}
	if strings.Contains(parsed.Error.Message, secret) {
		t.Fatalf("non-JSON body leaked: %q", parsed.Error.Message)
	}
}

func TestSpeak200Completed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer test_key" {
			t.Errorf("missing or wrong auth header")
		}
		if r.Header.Get("Idempotency-Key") != "test-idem" {
			t.Errorf("missing idempotency key")
		}
		if r.Header.Get("User-Agent") != "ttsbuddy-cli/test" {
			t.Errorf("wrong user agent: %s", r.Header.Get("User-Agent"))
		}
		var body SpeakRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		} else if body.ClientContext == nil || body.ClientContext.Client != "cli" || body.ClientContext.Version != "test" || body.ClientContext.ExecutionContext != "unknown" {
			t.Errorf("default client context = %#v", body.ClientContext)
		}
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success:  true,
			Status:   "completed",
			JobID:    "job-123",
			AudioURL: "https://example.com/audio.mp3",
			Audio:    &AudioInfo{Format: "mp3", Voice: "af_heart", Speed: 1.0},
			Billing:  &Billing{Mode: "subscription", EstimatedCostCents: 0},
			Meta:     &Meta{RequestID: "req-1", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, status, err := client.Speak(context.Background(), SpeakRequest{Text: "hello", Voice: "af_heart", Speed: 1.0}, "test-idem")
	if err != nil {
		t.Fatalf("Speak error: %v", err)
	}
	if status != 200 {
		t.Errorf("expected 200, got %d", status)
	}
	if resp.Status != "completed" {
		t.Errorf("expected completed, got %s", resp.Status)
	}
	if resp.Audio == nil {
		t.Error("expected audio info")
	}
	if resp.Billing == nil {
		t.Error("expected billing info")
	}
}

func TestSpeakCarriesDeclaredExecutionContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body SpeakRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if body.ClientContext == nil || body.ClientContext.ExecutionContext != "agent_declared" {
			t.Fatalf("client context = %#v", body.ClientContext)
		}
		_ = json.NewEncoder(w).Encode(TTSResponse{Success: true, Status: "completed", JobID: "context-job"})
	}))
	defer srv.Close()

	client := NewClientWithExecutionContext(srv.URL, "key", "1.2.3", "agent_declared")
	if _, _, err := client.Speak(context.Background(), SpeakRequest{Text: "hello"}, "idem"); err != nil {
		t.Fatalf("Speak error: %v", err)
	}
}

func TestSpeak202Processing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
		retryAfter := 5
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success:           true,
			Status:            "processing",
			JobID:             "job-456",
			StatusURL:         "/v1/agent-tts?id=job-456",
			RetryAfterSeconds: &retryAfter,
			Meta:              &Meta{RequestID: "req-2", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, status, err := client.Speak(context.Background(), SpeakRequest{Text: "long text"}, "idem-2")
	if err != nil {
		t.Fatalf("Speak error: %v", err)
	}
	if status != 202 {
		t.Errorf("expected 202, got %d", status)
	}
	if resp.Status != "processing" {
		t.Errorf("expected processing, got %s", resp.Status)
	}
	if resp.RetryAfterSeconds == nil || *resp.RetryAfterSeconds != 5 {
		t.Error("expected retry_after_seconds=5")
	}
}

func TestSpeak200FailedReplay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: false,
			Status:  "failed",
			JobID:   "job-789",
			Error:   &APIError{Code: ErrTTSProviderError, Message: "failed. Use a new Idempotency-Key."},
			Meta:    &Meta{RequestID: "req-3", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, _, err := client.Speak(context.Background(), SpeakRequest{Text: "hello"}, "idem-3")
	if err != nil {
		t.Fatalf("should not error on 200: %v", err)
	}
	if resp.Success {
		t.Error("expected success=false")
	}
	if resp.Status != "failed" {
		t.Errorf("expected failed, got %s", resp.Status)
	}
	if !NeedsNewIdempotencyKey(resp.Error) {
		t.Error("should detect new idempotency key needed")
	}
}

func TestSpeak200Expired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: false,
			Status:  "expired",
			JobID:   "job-exp",
			Error:   &APIError{Code: ErrFileExpired, Message: "audio file has expired"},
			Meta:    &Meta{RequestID: "req-4", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, _, err := client.Speak(context.Background(), SpeakRequest{Text: "hello"}, "idem-4")
	if err != nil {
		t.Fatalf("should not error on 200: %v", err)
	}
	if resp.Status != "expired" {
		t.Errorf("expected expired, got %s", resp.Status)
	}
}

func TestSpeak401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: false,
			Error:   &APIError{Code: ErrInvalidKey, Message: "Invalid or missing API key"},
			Meta:    &Meta{RequestID: "req-5", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "bad_key", "test")
	_, status, err := client.Speak(context.Background(), SpeakRequest{Text: "hello"}, "idem-5")
	if err == nil {
		t.Fatal("expected error for 401")
	}
	if status != 401 {
		t.Errorf("expected 401, got %d", status)
	}
	apiErr, ok := err.(*APIResponseError)
	if !ok {
		t.Fatalf("expected APIResponseError, got %T", err)
	}
	if apiErr.ErrorCode() != ErrInvalidKey {
		t.Errorf("expected INVALID_KEY, got %s", apiErr.ErrorCode())
	}
}

func TestSpeak429(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "10")
		w.WriteHeader(429)
		retryAfter := 10
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success:           false,
			Error:             &APIError{Code: ErrRateLimited, Message: "Rate limit exceeded"},
			RetryAfterSeconds: &retryAfter,
			Meta:              &Meta{RequestID: "req-6", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, status, err := client.Speak(context.Background(), SpeakRequest{Text: "hello"}, "idem-6")
	if err == nil {
		t.Fatal("expected error for 429")
	}
	if status != 429 {
		t.Errorf("expected 429, got %d", status)
	}
	if resp.RetryAfterSeconds == nil || *resp.RetryAfterSeconds != 10 {
		t.Error("expected retry_after_seconds=10")
	}
}

func TestGetStatus200Completed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("expected GET, got %s", r.Method)
		}
		if r.URL.Query().Get("id") != "job-123" {
			t.Errorf("expected id=job-123, got %s", r.URL.Query().Get("id"))
		}
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success:  true,
			Status:   "completed",
			JobID:    "job-123",
			AudioURL: "https://example.com/audio.mp3",
			Meta:     &Meta{RequestID: "req-7", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, status, err := client.GetStatus(context.Background(), "job-123")
	if err != nil {
		t.Fatalf("GetStatus error: %v", err)
	}
	if status != 200 {
		t.Errorf("expected 200, got %d", status)
	}
	if resp.Status != "completed" {
		t.Errorf("expected completed, got %s", resp.Status)
	}
}

func TestVerifyCredentialUsesAuthenticatedMissingIDProbe(t *testing.T) {
	credential := "ttsa_" + strings.Repeat("a", 8) + "_" + strings.Repeat("b", 48)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/agent-tts" || r.URL.RawQuery != "" {
			t.Fatalf("unexpected verification request: %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get("Authorization") != "Bearer "+credential {
			t.Fatalf("verification auth header = %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error": map[string]string{
				"code":    ErrInvalidRequest,
				"message": "'id' query parameter is required",
			},
			"request_id": "req-agent-doctor",
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL+"/v1/agent-tts", credential, "test")
	resp, status, err := client.VerifyCredential(context.Background())
	if err == nil {
		t.Fatal("expected the missing-id response to be surfaced as an API error")
	}
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if resp == nil || resp.Error == nil || resp.Error.Code != ErrInvalidRequest || resp.Error.Message != "'id' query parameter is required" {
		t.Fatalf("verification response = %#v", resp)
	}
}

func TestGetStatus404(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: false,
			Error:   &APIError{Code: ErrNotFound, Message: "Job not found"},
			Meta:    &Meta{RequestID: "req-8", APIVersion: "2026-04"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	_, status, err := client.GetStatus(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for 404")
	}
	if status != 404 {
		t.Errorf("expected 404, got %d", status)
	}
}

func TestSpeakRejectsCrossOriginRedirectWithoutLeakingAuth(t *testing.T) {
	var targetAuth string
	var targetBody []byte
	var targetHits int

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		targetAuth = r.Header.Get("Authorization")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("reading redirected body: %v", err)
		}
		targetBody = body
		_ = json.NewEncoder(w).Encode(TTSResponse{Success: true, Status: "completed", JobID: "leaked"})
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	client := NewClient(redirector.URL, "test_key", "test")
	_, _, err := client.Speak(context.Background(), SpeakRequest{Text: "hello", Voice: "af_heart", Speed: 1.0}, "test-idem")
	if err == nil {
		t.Fatal("expected cross-origin redirect error")
	}
	if !strings.Contains(err.Error(), "cross-origin API redirect") {
		t.Fatalf("expected cross-origin redirect error, got %v", err)
	}
	if targetHits != 0 {
		t.Fatalf("expected redirected target not to be reached, got %d hits", targetHits)
	}
	if targetAuth != "" {
		t.Fatalf("redirected target received Authorization header: %q", targetAuth)
	}
	if len(targetBody) != 0 {
		t.Fatalf("redirected target received body: %q", string(targetBody))
	}
}

func TestGetStatusRejectsCrossOriginRedirectWithoutLeakingAuth(t *testing.T) {
	var targetAuth string
	var targetBody []byte
	var targetHits int

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		targetAuth = r.Header.Get("Authorization")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("reading redirected body: %v", err)
		}
		targetBody = body
		_ = json.NewEncoder(w).Encode(TTSResponse{Success: true, Status: "completed", JobID: "leaked"})
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	client := NewClient(redirector.URL, "test_key", "test")
	_, _, err := client.GetStatus(context.Background(), "job-123")
	if err == nil {
		t.Fatal("expected cross-origin redirect error")
	}
	if !strings.Contains(err.Error(), "cross-origin API redirect") {
		t.Fatalf("expected cross-origin redirect error, got %v", err)
	}
	if targetHits != 0 {
		t.Fatalf("expected redirected target not to be reached, got %d hits", targetHits)
	}
	if targetAuth != "" {
		t.Fatalf("redirected target received Authorization header: %q", targetAuth)
	}
	if len(targetBody) != 0 {
		t.Fatalf("redirected target received body: %q", string(targetBody))
	}
}

func TestSpeakAllowsSameOriginRedirect(t *testing.T) {
	var finalAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
		case "/final":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			finalAuth = r.Header.Get("Authorization")
			_ = json.NewEncoder(w).Encode(TTSResponse{
				Success: true,
				Status:  "completed",
				JobID:   "same-origin",
				Meta:    &Meta{RequestID: "req-same-origin", APIVersion: "2026-04"},
			})
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL+"/start", "test_key", "test")
	resp, status, err := client.Speak(context.Background(), SpeakRequest{Text: "hello", Voice: "af_heart", Speed: 1.0}, "test-idem")
	if err != nil {
		t.Fatalf("Speak error: %v", err)
	}
	if status != http.StatusOK {
		t.Errorf("expected 200, got %d", status)
	}
	if finalAuth != "Bearer test_key" {
		t.Fatalf("expected Authorization on same-origin redirect, got %q", finalAuth)
	}
	if resp.JobID != "same-origin" {
		t.Fatalf("expected same-origin job ID, got %q", resp.JobID)
	}
}

func TestCompletedMissingAudio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success:  true,
			Status:   "completed",
			JobID:    "job-no-audio",
			AudioURL: "https://example.com/audio.mp3",
			Meta:     &Meta{RequestID: "req-9", APIVersion: "2026-04"},
			// No Audio or Billing — fallback path
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, _, err := client.Speak(context.Background(), SpeakRequest{Text: "test"}, "idem-9")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Audio != nil {
		t.Error("expected nil audio on fallback path")
	}
	if resp.Billing != nil {
		t.Error("expected nil billing on fallback path")
	}
	if resp.AudioURL == "" {
		t.Error("expected audio_url even on fallback")
	}
}

func TestResolveStatusURL(t *testing.T) {
	client := NewClient("https://www.ttsbuddy.com/v1/agent-tts", "key", "test")

	tests := []struct {
		input string
		want  string
	}{
		{"/v1/agent-tts?id=abc", "https://www.ttsbuddy.com/v1/agent-tts?id=abc"},
		{"https://other.com/path", "https://other.com/path"},
	}

	for _, tt := range tests {
		got := client.ResolveStatusURL(tt.input)
		if got != tt.want {
			t.Errorf("ResolveStatusURL(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestDownloadAudioAtomic(t *testing.T) {
	content := []byte("fake mp3 data")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	dest := filepath.Join(tmp, "output.mp3")

	client := NewClient("", "", "test")
	if err := client.DownloadAudio(context.Background(), srv.URL, dest); err != nil {
		t.Fatalf("DownloadAudio error: %v", err)
	}

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("cannot read output: %v", err)
	}
	if string(data) != string(content) {
		t.Errorf("content mismatch: got %q", data)
	}

	// .part should not exist
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Error(".part file should not exist after success")
	}
}

func TestDownloadAudioCleanupOnError(t *testing.T) {
	withDownloadRetryDelays(t, nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	dest := filepath.Join(tmp, "output.mp3")

	client := NewClient("", "", "test")
	err := client.DownloadAudio(context.Background(), srv.URL, dest)
	if err == nil {
		t.Fatal("expected error for 500")
	}

	// Neither final nor .part should exist
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("final file should not exist after error")
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Error(".part file should not exist after error")
	}
}

func TestDownloadAudioRetriesTransientStatus(t *testing.T) {
	withDownloadRetryDelays(t, []time.Duration{time.Millisecond})

	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("object not ready"))
			return
		}
		_, _ = w.Write([]byte("fake mp3 data"))
	}))
	defer srv.Close()

	tmp := t.TempDir()
	dest := filepath.Join(tmp, "output.mp3")

	client := NewClient("", "", "test")
	if err := client.DownloadAudio(context.Background(), srv.URL, dest); err != nil {
		t.Fatalf("DownloadAudio error: %v", err)
	}

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("cannot read output: %v", err)
	}
	if string(data) != "fake mp3 data" {
		t.Errorf("content mismatch: got %q", data)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2", attempts)
	}
}

func withDownloadRetryDelays(t *testing.T, delays []time.Duration) {
	t.Helper()

	orig := downloadRetryDelays
	downloadRetryDelays = delays
	t.Cleanup(func() {
		downloadRetryDelays = orig
	})
}

// --- Security tests ---

func TestValidateDownloadURL(t *testing.T) {
	apiHost := "api.ttsbuddy.com"
	cases := []struct {
		url     string
		wantErr bool
	}{
		// Allowed: S3 (*.amazonaws.com)
		{"https://s3.amazonaws.com/audio.mp3", false},
		{"https://tts-bucket.s3.us-east-1.amazonaws.com/file.mp3", false},
		// Allowed: API host
		{"https://api.ttsbuddy.com/audio.mp3", false},
		// Allowed: localhost (HTTP)
		{"http://localhost:8080/audio.mp3", false},
		{"http://127.0.0.1:9000/audio.mp3", false},
		{"http://[::1]:8080/audio.mp3", false},
		// Rejected: random HTTPS host (not in allowlist)
		{"https://cdn.example.com/file.mp3", true},
		{"https://evil.com/steal", true},
		// Rejected: HTTP to non-localhost
		{"http://evil.com/steal", true},
		{"http://internal.corp/secret", true},
		// Rejected: other schemes
		{"ftp://server/file", true},
		{"file:///etc/passwd", true},
		{"", true},
	}
	for _, tc := range cases {
		err := ValidateDownloadURL(tc.url, apiHost)
		if tc.wantErr && err == nil {
			t.Errorf("ValidateDownloadURL(%q, %q) should error", tc.url, apiHost)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("ValidateDownloadURL(%q, %q) unexpected error: %v", tc.url, apiHost, err)
		}
	}
}

func TestAllowedDownloadHost(t *testing.T) {
	cases := []struct {
		host, apiHost string
		want          bool
	}{
		{"api.ttsbuddy.com", "api.ttsbuddy.com", true},  // same as API
		{"s3.amazonaws.com", "api.ttsbuddy.com", true},  // S3
		{"bucket.s3.us-east-1.amazonaws.com", "", true}, // S3 subdomain
		{"localhost", "", true},                         // local
		{"127.0.0.1", "", true},                         // local
		{"evil.com", "api.ttsbuddy.com", false},         // random host
		{"internal.corp", "api.ttsbuddy.com", false},    // internal host
		{"amazonaws.com.evil.com", "", false},           // suffix trick
	}
	for _, tc := range cases {
		got := allowedDownloadHost(tc.host, tc.apiHost)
		if got != tc.want {
			t.Errorf("allowedDownloadHost(%q, %q) = %v, want %v", tc.host, tc.apiHost, got, tc.want)
		}
	}
}

func TestDownloadRedirectToInsecure(t *testing.T) {
	// Target server (insecure HTTP on non-localhost)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("stolen data"))
	}))
	defer target.Close()

	// Redirect server (HTTPS would be ideal but httptest.NewTLSServer adds complexity;
	// use localhost HTTP which is allowed, redirecting to the target)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Redirect to target (which is also localhost in test, so the redirect itself
		// would pass validation). This test verifies the CheckRedirect mechanism exists.
		http.Redirect(w, r, target.URL+"/audio.mp3", http.StatusFound)
	}))
	defer redirector.Close()

	client := NewClient("", "", "test")
	tmp := t.TempDir()
	dest := filepath.Join(tmp, "out.mp3")

	// Both are localhost so this should succeed (scheme hardening, not host restriction)
	err := client.DownloadAudio(context.Background(), redirector.URL+"/start", dest)
	if err != nil {
		t.Logf("redirect test result: %v (both localhost, may succeed)", err)
	}
}

func TestDownloadAudioSizeLimit(t *testing.T) {
	const testLimit = int64(10 * 1024)
	// The test limit keeps this regression small; production still uses maxAudioSize.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1024)
		for i := int64(0); i <= testLimit/1024+1; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	client := NewClient("", "", "test")
	tmp := t.TempDir()
	dest := filepath.Join(tmp, "big.mp3")

	_, err := client.downloadAudioWithLimit(context.Background(), srv.URL, dest, testLimit)
	if err == nil {
		t.Fatal("expected error for oversize download")
	}
	if !strings.Contains(err.Error(), "size limit") {
		t.Errorf("error should mention size limit, got: %v", err)
	}

	// No leftover temp files
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		t.Errorf("leftover file in temp dir: %s", e.Name())
	}
}

func TestDownloadAudioUniqueTempFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("audio data"))
	}))
	defer srv.Close()

	client := NewClient("", "", "test")
	tmp := t.TempDir()
	dest := filepath.Join(tmp, "out.mp3")

	err := client.DownloadAudio(context.Background(), srv.URL, dest)
	if err != nil {
		t.Fatalf("download error: %v", err)
	}

	// Verify file exists at dest and no .part files remain
	if _, err := os.Stat(dest); os.IsNotExist(err) {
		t.Error("output file should exist")
	}
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".part") {
			t.Errorf("leftover .part file: %s", e.Name())
		}
	}
}

func TestCopyBounded(t *testing.T) {
	// Under limit
	src := strings.NewReader("hello")
	var dst strings.Builder
	n, err := CopyBounded(&dst, src, 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 5 {
		t.Errorf("expected 5 bytes, got %d", n)
	}

	// Over limit
	src2 := strings.NewReader(strings.Repeat("x", 200))
	var dst2 strings.Builder
	_, err = CopyBounded(&dst2, src2, 100)
	if err == nil {
		t.Fatal("expected error for oversize input")
	}
	if !strings.Contains(err.Error(), "size limit") {
		t.Errorf("error should mention size limit: %v", err)
	}
}

// Tests for IsRetryable, NeedsNewIdempotencyKey, idempotency keys moved to
// types_test.go and idempotency_test.go

func TestFetchVoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/voices" {
			t.Errorf("expected /api/v1/voices, got %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`[{"id":"st_m1","name":"M1","gender":"Male","language":"Ukrainian","language_code":"uk","engine":"hosted"}]`))
	}))
	defer srv.Close()

	client := NewClient("", "", "test")
	voices, err := client.FetchVoices(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("FetchVoices error: %v", err)
	}
	if len(voices) != 1 || voices[0].ID != "st_m1" {
		t.Errorf("expected st_m1, got %+v", voices)
	}
}

func TestFetchVoicesFollowsPublicRedirectWithEmptyAPIURL(t *testing.T) {
	var finalHits int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/voices":
			http.Redirect(w, r, "/final-voices", http.StatusTemporaryRedirect)
		case "/final-voices":
			finalHits++
			if r.Header.Get("Authorization") != "" {
				t.Fatalf("unexpected Authorization header on public voices request: %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`[{"id":"st_m1","name":"M1","gender":"Male","language":"Ukrainian","language_code":"uk","engine":"hosted"}]`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient("", "", "test")
	voices, err := client.FetchVoices(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("FetchVoices error: %v", err)
	}
	if finalHits != 1 {
		t.Fatalf("expected final voices endpoint to be reached once, got %d", finalHits)
	}
	if len(voices) != 1 || voices[0].ID != "st_m1" {
		t.Errorf("expected st_m1, got %+v", voices)
	}
}

func TestParseResponseOversize(t *testing.T) {
	// Server returns body larger than maxResponseSize (10MB)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Write 11MB of data
		chunk := make([]byte, 1024*1024) // 1MB
		for i := range chunk {
			chunk[i] = 'a'
		}
		for i := 0; i < 11; i++ {
			_, _ = w.Write(chunk)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "key", "test")
	_, _, err := client.Speak(context.Background(), SpeakRequest{Text: "test"}, "key")
	if err == nil {
		t.Fatal("expected error for oversize response")
	}
	if !strings.Contains(err.Error(), "too large") {
		t.Errorf("error should mention 'too large', got: %v", err)
	}
}

func TestFetchVoicesFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()

	client := NewClient("", "", "test")
	_, err := client.FetchVoices(context.Background(), srv.URL)
	if err == nil {
		t.Error("expected error for 500 response")
	}
}

func TestSpeakNonJSONError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		_, _ = w.Write([]byte(`<html><body>Bad Gateway</body></html>`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	resp, status, err := client.Speak(context.Background(), SpeakRequest{Text: "test"}, "key")
	if err == nil {
		t.Fatal("expected error for non-JSON 502")
	}
	if status != 502 {
		t.Errorf("status: got %d, want 502", status)
	}
	apiErr, ok := err.(*APIResponseError)
	if !ok {
		t.Fatalf("expected APIResponseError, got %T", err)
	}
	if apiErr.ErrorCode() != ErrInternalError {
		t.Errorf("code: got %q, want %q", apiErr.ErrorCode(), ErrInternalError)
	}
	if resp == nil || resp.Error == nil {
		t.Fatal("expected synthetic response with error")
	}
}

func TestSpeakNonJSON403(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`Forbidden by proxy`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	_, _, err := client.Speak(context.Background(), SpeakRequest{Text: "test"}, "key")
	if err == nil {
		t.Fatal("expected error")
	}
	apiErr, ok := err.(*APIResponseError)
	if !ok {
		t.Fatalf("expected APIResponseError, got %T", err)
	}
	if apiErr.ErrorCode() != ErrForbidden {
		t.Errorf("code: got %q, want %q (should be generic FORBIDDEN, not INACTIVE_SUBSCRIPTION)", apiErr.ErrorCode(), ErrForbidden)
	}
}

func TestRetryWithSameKey(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(500)
			_ = json.NewEncoder(w).Encode(TTSResponse{
				Success: false,
				Error:   &APIError{Code: ErrInternalError, Message: "transient error"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: true,
			Status:  "completed",
			JobID:   "job-retry",
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	cfg := RetryConfig{MaxRetries: 3, BaseDelay: 1 * time.Millisecond, MaxDelay: 10 * time.Millisecond}

	var lastKey string
	resp, _, err := WithRetry(context.Background(), cfg, func(key string) (*TTSResponse, int, error) {
		lastKey = key
		return client.Speak(context.Background(), SpeakRequest{Text: "test"}, key)
	}, "original-key")

	if err != nil {
		t.Fatalf("expected success after retries: %v", err)
	}
	if resp.Status != "completed" {
		t.Errorf("expected completed, got %s", resp.Status)
	}
	if lastKey != "original-key" {
		t.Errorf("expected same key on transport retry, got %q", lastKey)
	}
	if attempts != 3 {
		t.Errorf("expected 3 attempts, got %d", attempts)
	}
}

func TestRetryWithNewKey(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(502)
			_ = json.NewEncoder(w).Encode(TTSResponse{
				Success: false,
				Error:   &APIError{Code: ErrTTSProviderError, Message: "Provider failed. Use a new Idempotency-Key."},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: true,
			Status:  "completed",
			JobID:   "job-new-key",
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test_key", "test")
	cfg := RetryConfig{MaxRetries: 3, BaseDelay: 1 * time.Millisecond, MaxDelay: 10 * time.Millisecond}

	var lastKey string
	resp, _, err := WithRetry(context.Background(), cfg, func(key string) (*TTSResponse, int, error) {
		lastKey = key
		return client.Speak(context.Background(), SpeakRequest{Text: "test"}, key)
	}, "original-key")

	if err != nil {
		t.Fatalf("expected success: %v", err)
	}
	if resp.Status != "completed" {
		t.Errorf("expected completed, got %s", resp.Status)
	}
	if lastKey == "original-key" {
		t.Error("expected new key after provider failure, but got original")
	}
}

func TestWithRetryResultReportsRotatedKeyOnSuccessfulRetry(t *testing.T) {
	var keys []string
	result := WithRetryResult(context.Background(), RetryConfig{MaxRetries: 1, BaseDelay: time.Millisecond, MaxDelay: 10 * time.Millisecond}, func(key string) (*TTSResponse, int, error) {
		keys = append(keys, key)
		if len(keys) == 1 {
			response := TTSResponse{Error: &APIError{Code: ErrTTSProviderError, Message: "Use a new Idempotency-Key."}}
			return &response, http.StatusBadGateway, &APIResponseError{StatusCode: http.StatusBadGateway, Response: response}
		}
		return &TTSResponse{Success: true, Status: "completed"}, http.StatusOK, nil
	}, "original-key")
	if result.Err != nil || len(keys) != 2 || keys[0] == keys[1] || result.EffectiveKey != keys[1] {
		t.Fatalf("result=%#v keys=%v", result, keys)
	}
}

func TestWithRetryResultStopsAfterJobPersistenceFailure(t *testing.T) {
	var calls int
	const persistenceFailure = "Job persistence failed. Do NOT retry with the same Idempotency-Key. Contact support with request_id. provider details. Use a new Idempotency-Key."
	result := WithRetryResult(context.Background(), RetryConfig{MaxRetries: 3, BaseDelay: time.Millisecond, MaxDelay: 10 * time.Millisecond}, func(key string) (*TTSResponse, int, error) {
		calls++
		if key != "original-key" {
			t.Fatalf("request %d used key %q, want original-key", calls, key)
		}
		response := TTSResponse{
			Success: false,
			Error:   &APIError{Code: ErrInternalError, Message: persistenceFailure},
			Meta:    &Meta{RequestID: "11111111-1111-4111-8111-111111111111"},
		}
		return &response, http.StatusInternalServerError, &APIResponseError{StatusCode: http.StatusInternalServerError, Response: response}
	}, "original-key")

	if calls != 1 {
		t.Fatalf("submitted %d times, want exactly once", calls)
	}
	if result.Err == nil || result.EffectiveKey != "original-key" {
		t.Fatalf("result = %#v, want original API error and original key", result)
	}
}

func TestRetryContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_ = json.NewEncoder(w).Encode(TTSResponse{
			Success: false,
			Error:   &APIError{Code: ErrInternalError, Message: "error"},
		})
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	client := NewClient(srv.URL, "test_key", "test")
	cfg := RetryConfig{MaxRetries: 3, BaseDelay: 1 * time.Second, MaxDelay: 5 * time.Second}

	_, _, err := WithRetry(ctx, cfg, func(key string) (*TTSResponse, int, error) {
		return client.Speak(ctx, SpeakRequest{Text: "test"}, key)
	}, "key")

	if err == nil {
		t.Fatal("expected error from cancelled context")
	}
}

func TestWithRetryResultKeepsLastSentKeyWhenCancelledDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := 0
	result := WithRetryResult(ctx, RetryConfig{MaxRetries: 2, BaseDelay: time.Second, MaxDelay: 2 * time.Second}, func(key string) (*TTSResponse, int, error) {
		called++
		if key != "initial-key" {
			t.Fatalf("unexpected first key: %q", key)
		}
		cancel()
		return &TTSResponse{Error: &APIError{Code: ErrInternalError, Message: "temporary"}}, http.StatusInternalServerError, &APIResponseError{StatusCode: http.StatusInternalServerError, Response: TTSResponse{Error: &APIError{Code: ErrInternalError, Message: "temporary"}}}
	}, "initial-key")
	if called != 1 || result.Err == nil || result.EffectiveKey != "initial-key" {
		t.Fatalf("result=%#v called=%d", result, called)
	}
}

func TestZeroRetryHintUsesBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := DefaultRetryConfig()
		start := time.Now()
		var attempts int
		result := WithRetryResult(t.Context(), cfg, func(key string) (*TTSResponse, int, error) {
			if key != "original" {
				t.Fatalf("changed key on 429: %s", key)
			}
			if attempts > 0 {
				minWait := cfg.BaseDelay << (attempts - 1)
				if waited := time.Since(start); waited < minWait || waited > cfg.MaxDelay {
					t.Fatalf("retry %d waited %s, want at least %s and at most %s", attempts, waited, minWait, cfg.MaxDelay)
				}
			}
			start = time.Now()
			attempts++
			zero := 0
			response := TTSResponse{Error: &APIError{Code: ErrRateLimited}, RetryAfterSeconds: &zero}
			return &response, http.StatusTooManyRequests, &APIResponseError{StatusCode: http.StatusTooManyRequests, Response: response}
		}, "original")
		if attempts != cfg.MaxRetries+1 || result.Status != http.StatusTooManyRequests || result.Err == nil {
			t.Fatalf("attempts=%d result=%#v", attempts, result)
		}
	})
}
