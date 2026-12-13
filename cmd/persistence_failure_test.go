package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

func TestSpeakAndWebStopOnJobPersistenceFailure(t *testing.T) {
	const requestID = "33333333-3333-4333-8333-333333333333"
	const privateDetail = "provider-task-secret-321"
	for _, command := range []string{"speak", "web"} {
		for _, jsonOutput := range []bool{false, true} {
			t.Run(command+"/json="+map[bool]string{true: "true", false: "false"}[jsonOutput], func(t *testing.T) {
				home := t.TempDir()
				var calls atomic.Int32
				apiURL := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost {
						t.Errorf("method = %s, want POST", r.Method)
					}
					if r.Header.Get("Idempotency-Key") == "" {
						t.Error("missing idempotency key")
					}
					calls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"success": false,
						"error": map[string]string{
							"code":    api.ErrInternalError,
							"message": "Job persistence failed. Do NOT retry with the same Idempotency-Key. Contact support with request_id. " + privateDetail + ". Use a new Idempotency-Key.",
						},
						"meta": map[string]string{"request_id": requestID, "api_version": "2026-04"},
					})
				}))

				env := envForTest(home, apiURL, "ttsb_test_key")
				args := []string{"speak", "safe fixture input", "--no-download"}
				if command == "web" {
					args = []string{"web", "https://example.com/article", "--no-download"}
					env = append(env, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
				}
				if jsonOutput {
					args = append(args, "--json")
				}
				result := runCLI(t, env, args...)
				assertExitCode(t, result, 1)
				if got := calls.Load(); got != 1 {
					t.Fatalf("made %d POST requests, want exactly one", got)
				}
				if jsonOutput {
					var payload api.CLIError
					if err := json.Unmarshal([]byte(result.Stdout), &payload); err != nil {
						t.Fatalf("decode error JSON %q: %v", result.Stdout, err)
					}
					if payload.Error.Retryable || payload.Error.Action != nil || payload.Error.IdempotencyKey != "" || !payload.Error.HumanActionRequired || payload.Error.Reason != "JOB_PERSISTENCE_FAILED" {
						t.Fatalf("unsafe JSON recovery payload: %#v", payload.Error)
					}
					if !strings.Contains(payload.Error.Message, requestID) || !strings.Contains(payload.Error.NextAction, "Do not retry or rotate") {
						t.Fatalf("missing stop/support guidance: %#v", payload.Error)
					}
					if strings.Contains(result.Stdout, privateDetail) || strings.Contains(result.Stdout, "Use a new Idempotency-Key") {
						t.Fatalf("untrusted or contradictory server text leaked: %s", result.Stdout)
					}
				} else {
					assertContains(t, result.Stderr, requestID, "stderr")
					assertContains(t, result.Stderr, "Do not retry or rotate", "stderr")
					assertContains(t, result.Stderr, "support@ttsbuddy.com", "stderr")
					assertNotContains(t, result.Stderr, privateDetail, "stderr")
					assertNotContains(t, result.Stderr, "Use a new Idempotency-Key", "stderr")
				}
			})
		}
	}
}

func TestSubmissionFailurePrefersPersistenceStopAfterContextCancellation(t *testing.T) {
	const requestID = "44444444-4444-4444-8444-444444444444"
	response := &api.TTSResponse{
		Error: &api.APIError{
			Code:    api.ErrInternalError,
			Message: "Job persistence failed. Do NOT retry with the same Idempotency-Key. Contact support with request_id.",
		},
		Meta: &api.Meta{RequestID: requestID},
	}
	err := &api.APIResponseError{StatusCode: http.StatusInternalServerError, Response: *response}
	result := api.RetryResult{Response: response, Status: http.StatusInternalServerError, Err: err, EffectiveKey: "last-key"}
	mapped := classifySubmissionFailure(result, true, "", "interrupted while submitting the request")
	if mapped.reason != "JOB_PERSISTENCE_FAILED" || mapped.retryable || mapped.idempotencyKey != "" || !strings.Contains(mapped.msg, requestID) {
		t.Fatalf("cancellation masked server stop response: %#v", mapped)
	}
}

func TestJobPersistenceFailureUsesNarrowAPIRecognition(t *testing.T) {
	response := api.TTSResponse{Error: &api.APIError{
		Code:    api.ErrInternalError,
		Message: "TTS generation failed; do NOT retry with the same Idempotency-Key",
	}}
	if mapped := classifyAPIError(&api.APIResponseError{StatusCode: http.StatusInternalServerError, Response: response}, http.StatusInternalServerError); mapped.reason == "JOB_PERSISTENCE_FAILED" {
		t.Fatalf("unrelated internal error was classified as job persistence failure: %#v", mapped)
	}
}

func TestExplicitKeyStopsBeforeAutomaticRotation(t *testing.T) {
	for _, command := range []string{"speak", "web"} {
		t.Run(command, func(t *testing.T) {
			var calls atomic.Int32
			apiURL := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "caller-key" {
					t.Errorf("unexpected %s or changed key", r.Method)
				}
				if calls.Add(1) > 1 {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(api.TTSResponse{Error: &api.APIError{
					Code: api.ErrTTSProviderError, Message: "private detail. Use a new Idempotency-Key.",
				}})
			}))
			env := envForTest(t.TempDir(), apiURL, "ttsb_test_key")
			input := "-"
			if command == "web" {
				input = "https://example.com/article"
				env = append(env, "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
			}
			result := runCLIInput(t, "test input", env, "--json", "--execution-context", "agent", command, input, "--idempotency-key", "caller-key")
			assertExitCode(t, result, 1)
			if got := calls.Load(); got != 1 {
				t.Fatalf("made %d POST requests, want one", got)
			}
			var payload api.CLIError
			if err := json.Unmarshal([]byte(result.Stdout), &payload); err != nil {
				t.Fatal(err)
			}
			e := payload.Error
			if e.Reason != "NEW_REQUEST_REQUIRED" || e.ServerCode != api.ErrTTSProviderError || !e.HumanActionRequired || e.Retryable || e.Action != nil || e.IdempotencyKey != "" {
				t.Fatalf("unsafe retry guidance: %#v", e)
			}
			assertContains(t, e.NextAction, "fresh idempotency key", "next action")
			assertNotContains(t, result.Stdout, "private detail", "error")
		})
	}
}
