package api

import (
	"fmt"
	"strings"
)

const maxRecoveryRetryAfterSeconds = int64(9223372036)

// Error code constants matching the agent-tts API.
const (
	ErrInvalidKey           = "INVALID_KEY"
	ErrInactiveSubscription = "INACTIVE_SUBSCRIPTION"
	ErrNoAPIAccess          = "NO_API_ACCESS"
	ErrRateLimited          = "RATE_LIMITED"
	ErrUsageLimitExceeded   = "USAGE_LIMIT_EXCEEDED"
	ErrInvalidRequest       = "INVALID_REQUEST"
	ErrTextTooLong          = "TEXT_TOO_LONG"
	ErrNotFound             = "NOT_FOUND"
	ErrFileExpired          = "FILE_EXPIRED"
	ErrTTSProviderError     = "TTS_PROVIDER_ERROR"
	ErrInternalError        = "INTERNAL_ERROR"
)

const jobPersistenceFailurePrefix = "Job persistence failed."
const jobPersistenceNoRetryInstruction = "Do NOT retry with the same Idempotency-Key"

// SpeakRequest is the POST body for agent-tts.
type SpeakRequest struct {
	Text            string         `json:"text"`
	Voice           string         `json:"voice,omitempty"`
	Speed           float64        `json:"speed,omitempty"`
	Language        string         `json:"language,omitempty"`
	Source          string         `json:"source,omitempty"`
	Webpage         string         `json:"webpage,omitempty"`
	SourceTitle     string         `json:"source_title,omitempty"`
	ArticleLanguage string         `json:"article_language,omitempty"`
	Translate       string         `json:"translate,omitempty"`
	ClientContext   *ClientContext `json:"client_context,omitempty"`
}

// ClientContext is the analytics-only attribution declaration attached to a
// synthesis request. The API normalizes the execution_context value and never
// uses it for authorization or billing.
type ClientContext struct {
	Client           string `json:"client,omitempty"`
	Version          string `json:"version,omitempty"`
	Build            string `json:"build,omitempty"`
	ExecutionContext string `json:"execution_context,omitempty"`
}

// TTSResponse is the unified response shape from agent-tts.
// Pointer fields handle optional data (e.g. ExpiresAt is nil for new non-persisted jobs).
type TTSResponse struct {
	Success           bool       `json:"success"`
	Status            string     `json:"status,omitempty"`
	JobID             string     `json:"job_id,omitempty"`
	AudioURL          string     `json:"audio_url,omitempty"`
	StatusURL         string     `json:"status_url,omitempty"`
	RetryAfterSeconds *int       `json:"retry_after_seconds,omitempty"`
	Progress          *Progress  `json:"progress,omitempty"`
	Audio             *AudioInfo `json:"audio,omitempty"`
	Billing           *Billing   `json:"billing,omitempty"`
	Stats             *Stats     `json:"stats,omitempty"`
	Error             *APIError  `json:"error,omitempty"`
	Meta              *Meta      `json:"meta,omitempty"`
}

// Progress contains provider-backed job progress. Percent is absent when unknown.
type Progress struct {
	Phase   string `json:"phase,omitempty"`
	Percent *int   `json:"percent,omitempty"`
	Message string `json:"message,omitempty"`
}

// AudioInfo contains audio file metadata. All fields except Format may be absent.
type AudioInfo struct {
	RenderLanguage  string   `json:"render_language,omitempty"`
	EffectiveEngine string   `json:"effective_engine,omitempty"`
	NativeVoice     string   `json:"native_voice,omitempty"`
	ModelRevision   string   `json:"model_revision,omitempty"`
	DurationSeconds *float64 `json:"duration_seconds,omitempty"`
	DurationSource  string   `json:"duration_source,omitempty"`
	FileSizeBytes   *int64   `json:"file_size_bytes,omitempty"`
	FileSizeSource  string   `json:"file_size_source,omitempty"`
	Format          string   `json:"format"`
	Voice           string   `json:"voice"`
	Speed           float64  `json:"speed"`
	ExpiresAt       string   `json:"expires_at,omitempty"`
}

// Stats contains final generation statistics.
type Stats struct {
	CharactersCount          *int     `json:"characters_count,omitempty"`
	SpeechLengthSeconds      *float64 `json:"speech_length_seconds,omitempty"`
	DurationSource           string   `json:"duration_source,omitempty"`
	FileSizeBytes            *int64   `json:"file_size_bytes,omitempty"`
	FileSizeSource           string   `json:"file_size_source,omitempty"`
	GenerationSeconds        *float64 `json:"generation_seconds,omitempty"`
	GenerationCharsPerSecond *float64 `json:"generation_chars_per_second,omitempty"`
}

// Billing contains subscription usage data. Limit/Remaining are nil for unlimited tiers.
type Billing struct {
	Mode                    string   `json:"mode"`
	EstimatedCostCents      int      `json:"estimated_cost_cents"`
	MonthlyMinutesUsed      *float64 `json:"monthly_minutes_used,omitempty"`
	MonthlyMinutesLimit     *float64 `json:"monthly_minutes_limit"`
	MonthlyMinutesRemaining *float64 `json:"monthly_minutes_remaining"`
}

// APIError is the structured error from the API.
type APIError struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

// Meta contains request metadata.
type Meta struct {
	RequestID        string `json:"request_id"`
	ProcessingTimeMs *int   `json:"processing_time_ms,omitempty"`
	APIVersion       string `json:"api_version"`
	Source           string `json:"source,omitempty"`
	SourceURL        string `json:"source_url,omitempty"`
	SourceLanguage   string `json:"source_language,omitempty"`
	TargetLanguage   string `json:"target_language,omitempty"`
	Translated       *bool  `json:"translated,omitempty"`
}

// APIResponseError wraps an API error response as a Go error.
type APIResponseError struct {
	StatusCode int
	Response   TTSResponse
}

func (e *APIResponseError) Error() string {
	if e.Response.Error != nil {
		return fmt.Sprintf("API error %d: [%s] %s", e.StatusCode, e.Response.Error.Code, e.Response.Error.Message)
	}
	return fmt.Sprintf("API error %d", e.StatusCode)
}

// ErrorCode returns the API error code, or empty string if none.
func (e *APIResponseError) ErrorCode() string {
	if e.Response.Error != nil {
		return e.Response.Error.Code
	}
	return ""
}

// CLIError represents a local CLI failure for --json output.
type CLIError struct {
	Success bool           `json:"success"`
	Error   CLIErrorDetail `json:"error"`
}

// CLIErrorDetail is the stable machine-readable error envelope. Optional
// recovery fields are additive so existing consumers can continue reading
// error.code and error.message.
type CLIErrorDetail struct {
	Details             map[string]any `json:"details,omitempty"`
	Code                string         `json:"code"`
	Message             string         `json:"message"`
	ServerCode          string         `json:"server_code,omitempty"`
	Reason              string         `json:"reason,omitempty"`
	Retryable           bool           `json:"retryable"`
	RetryAfterSeconds   int            `json:"retry_after_seconds,omitempty"`
	NextAction          string         `json:"next_action,omitempty"`
	Action              *CLIAction     `json:"action,omitempty"`
	HumanActionRequired bool           `json:"human_action_required,omitempty"`
	// IdempotencyKey is returned only when a submission outcome is ambiguous,
	// allowing an operator to retry the identical request without guessing a
	// new identity. It is never a credential or a copy of input text.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// CLIAction is an optional machine-readable recovery action. Argv is only
// populated when the CLI can construct a complete, safe command from known
// state; callers must provide any values listed in RequiredInputs.
type CLIAction struct {
	Type           string   `json:"type"`
	Argv           []string `json:"argv,omitempty"`
	RequiredInputs []string `json:"required_inputs,omitempty"`
	URL            string   `json:"url,omitempty"`
}

// NewCLIError creates a CLIError for local failures.
func NewCLIError(code, message string) CLIError {
	e := CLIError{Success: false}
	e.Error.Code = code
	e.Error.Message = message
	return e
}

// NewCLIErrorWithRecovery creates an additive recovery-aware error envelope.
func NewCLIErrorWithRecovery(code, message, reason, nextAction string, retryable bool, retryAfterSeconds int) CLIError {
	e := NewCLIError(code, message)
	e.Error.Reason = reason
	e.Error.NextAction = nextAction
	e.Error.Retryable = retryable
	if retryAfterSeconds >= 1 && int64(retryAfterSeconds) <= maxRecoveryRetryAfterSeconds {
		e.Error.RetryAfterSeconds = retryAfterSeconds
	}
	return e
}

// IsRetryable returns true if the error/status combination should be retried.
func IsRetryable(code string, httpStatus int) bool {
	if httpStatus == 429 {
		return true
	}
	if httpStatus == 502 || httpStatus == 500 {
		return true
	}
	return false
}

// IsJobPersistenceFailure identifies the server's stop response for a job
// whose provider submission succeeded but could not be safely persisted. The
// API currently uses INTERNAL_ERROR for this response, so require both its
// stable message prefix and explicit same-key stop instruction. Treating
// appended server details as part of the signal is safe because this detector
// only stops automatic submission retries; user-facing output is separately
// allowlisted.
func IsJobPersistenceFailure(response *TTSResponse) bool {
	if response == nil || response.Error == nil || response.Error.Code != ErrInternalError {
		return false
	}
	message := strings.ToLower(response.Error.Message)
	return strings.HasPrefix(message, strings.ToLower(jobPersistenceFailurePrefix)) &&
		strings.Contains(message, strings.ToLower(jobPersistenceNoRetryInstruction))
}

// NeedsNewIdempotencyKey returns true if the error message indicates
// the client should generate a fresh idempotency key before retrying.
func NeedsNewIdempotencyKey(err *APIError) bool {
	if err == nil {
		return false
	}
	return contains(err.Message, "new Idempotency-Key") || contains(err.Message, "Use a new Idempotency-Key")
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
