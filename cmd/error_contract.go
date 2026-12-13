package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/clerkfapi"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

var canonicalRequestID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// structuredExitError keeps human copy and machine recovery metadata together.
// The metadata is intentionally fixed/allowlisted; provider strings are never
// copied into a JSON envelope.
func structuredExitError(code int, message, errorCode, reason, nextAction string, retryable bool, retryAfter int) *exitError {
	return &exitError{
		code:              code,
		msg:               message,
		errorCode:         errorCode,
		reason:            reason,
		nextAction:        nextAction,
		retryable:         retryable,
		retryAfterSeconds: retryAfter,
	}
}

func structuredErrorPayload(err *exitError) api.CLIError {
	if err == nil {
		return api.NewCLIError("CLI_ERROR", "command failed")
	}
	code := err.errorCode
	if code == "" {
		code = "CLI_ERROR"
	}
	payload := api.NewCLIErrorWithRecovery(code, err.msg, err.reason, err.nextAction, err.retryable, err.retryAfterSeconds)
	payload.Error.ServerCode = err.serverCode
	payload.Error.Action = err.action
	payload.Error.HumanActionRequired = err.reason == "BROWSER_AUTH_REQUIRED" || err.reason == "PAYMENT_ACTION_REQUIRED" || err.reason == "PAYMENT_SETUP_REQUIRED" || err.reason == "BILLING_AUTHORIZATION_REQUIRED" || err.reason == "BILLING_MANUAL_REVIEW_REQUIRED" || err.reason == "JOB_PERSISTENCE_FAILED" || err.reason == "NEW_REQUEST_REQUIRED"
	payload.Error.IdempotencyKey = err.idempotencyKey
	payload.Error.Details = err.details
	return payload
}

func classifyJobPersistenceFailure(response *api.TTSResponse) *exitError {
	message := "The TTS service could not confirm this job's saved state. Do not retry or rotate the idempotency key. Contact support@ttsbuddy.com."
	nextAction := "Do not retry or rotate the idempotency key. Contact support@ttsbuddy.com and provide the request ID if available."
	mapped := structuredExitError(1, message, "CLI_ERROR", "JOB_PERSISTENCE_FAILED", nextAction, false, 0)
	mapped.serverCode = api.ErrInternalError

	if response != nil && response.Meta != nil && validRequestID(response.Meta.RequestID) {
		requestID := response.Meta.RequestID
		mapped.msg += " Provide request ID " + requestID + "."
		mapped.nextAction = "Do not retry or rotate the idempotency key. Contact support@ttsbuddy.com with request_id " + requestID + "."
		mapped.details = map[string]any{"request_id": requestID}
	}
	return mapped
}

// validRequestID accepts canonical RFC UUIDs only. Error responses may contain
// arbitrary text; never include an unvalidated value in user-facing guidance.
func validRequestID(value string) bool {
	return canonicalRequestID.MatchString(value)
}

func classifyClerkAuthError(err error, signup bool) *exitError {
	if err == nil {
		return structuredExitError(1, "email authentication failed", "AUTH_ERROR", "AUTH_FAILED", authMethodSuggestion, false, 0)
	}
	code := clerkfapi.FailureCode(err)
	message := "email authentication failed. " + authMethodSuggestion
	next := authMethodSuggestion
	reason := "AUTH_FAILED"
	retryable := false
	var providerRetryAfter int
	var requestErr *clerkfapi.RequestError
	if errors.As(err, &requestErr) && requestErr.RetryAfterSeconds >= 1 && requestErr.RetryAfterSeconds <= 300 {
		providerRetryAfter = requestErr.RetryAfterSeconds
	}
	if requestErr != nil {
		// RequestError.Error is a fixed, provider-safe status phrase. Preserve
		// that useful context for unknown 4xx responses without exposing Clerk
		// response bodies or account identifiers.
		message = requestErr.Error()
		reason = "AUTH_PROVIDER_ERROR"
	}
	switch {
	case clerkfapi.IsSignupEmailExists(err):
		message = "An account already exists for this email. " + authMethodSuggestion + ". For structured login, run: ttsbuddy auth email start --email <address> --json"
		reason = "ACCOUNT_ALREADY_EXISTS"
		next = "ttsbuddy auth email start --email <address> --json"
	case clerkfapi.IsSignupBrowserFallback(err):
		message = "This signup needs a browser step. Run: ttsbuddy auth browser"
		reason = "BROWSER_AUTH_REQUIRED"
		next = "ttsbuddy auth browser"
	case clerkfapi.IsBrowserAuthRequired(err):
		message = "This sign-in needs a browser step. Run: ttsbuddy auth browser"
		reason = "BROWSER_AUTH_REQUIRED"
		next = "ttsbuddy auth browser"
	case clerkfapi.IsEmailCodeExpired(err):
		message = "The email code expired. Start a new email authentication challenge."
		reason = "CODE_EXPIRED"
		if signup {
			next = "ttsbuddy auth email start --email <address> --signup --json"
		} else {
			next = "ttsbuddy auth email start --email <address> --json"
		}
	case clerkfapi.IsEmailCodeIncorrect(err):
		message = "The email code was incorrect. Retry the same challenge, or start a new one if needed."
		reason = "INVALID_CODE"
		retryable = true
		next = "ttsbuddy auth email verify --challenge-id <id> --code-stdin --json"
	case code == "form_email_address_blocked":
		message = signupEmailAddressBlockedMessage + ". Or run: ttsbuddy auth browser"
		reason = "EMAIL_ADDRESS_NOT_ACCEPTED"
	case code == "form_param_format_invalid" || code == "form_param_missing":
		message = "the supplied authentication input was not accepted. Check the provided values and try again."
		if requestErr != nil {
			// Keep the status truthful when Clerk reports a different client
			// error (for example HTTP 400), while retaining its fixed,
			// provider-safe wording.
			message = requestErr.Error() + ": " + message
		}
		reason = "INVALID_INPUT"
		if signup {
			next = "ttsbuddy auth email start --email <address> --signup --json"
		} else {
			next = "ttsbuddy auth email start --email <address> --json"
		}
	case code == "form_identifier_not_found":
		message = "No TTS Buddy account was found for this email. To create one, run: ttsbuddy auth email --signup. Structured automation: ttsbuddy auth email start --email <address> --signup --json"
		reason = "ACCOUNT_NOT_FOUND"
		next = "ttsbuddy auth email start --email <address> --signup --json"
	case code == "form_identifier_exists" || code == "identifier_exists" || code == "email_address_exists" || code == "email_exists":
		message = "An account already exists for this email. " + authMethodSuggestion + ". For structured login, run: ttsbuddy auth email start --email <address> --json"
		reason = "ACCOUNT_ALREADY_EXISTS"
		next = "ttsbuddy auth email start --email <address> --json"
	case code == "form_code_incorrect" || code == "form_code_invalid":
		message = "The email code was incorrect. Retry the same challenge, or start a new one if needed."
		reason = "INVALID_CODE"
		retryable = true
		next = "ttsbuddy auth email verify --challenge-id <id> --code-stdin --json"
	case code == "form_code_expired":
		message = "The email code expired. Start a new email authentication challenge."
		reason = "CODE_EXPIRED"
		if signup {
			next = "ttsbuddy auth email start --email <address> --signup --json"
		} else {
			next = "ttsbuddy auth email start --email <address> --json"
		}
	case code == "captcha_required" || code == "legal_acceptance_required" || code == "legal_accepted_required" || code == "mfa_required" || code == "multi_factor_required" || code == "second_factor_required" || code == "needs_second_factor" || code == "client_trust_required" || code == "needs_client_trust" || code == "new_password_required" || code == "needs_new_password":
		message = "This sign-in needs a browser step. Run: ttsbuddy auth browser"
		reason = "BROWSER_AUTH_REQUIRED"
		next = "ttsbuddy auth browser"
	case code == "rate_limit_exceeded" || code == "too_many_requests":
		message = "Clerk rate limited this request. Wait before trying again."
		reason = "RATE_LIMITED"
		retryable = true
		next = "Wait for the provided retry delay or bounded backoff, then retry the authentication command."
	case requestErr != nil && requestErr.StatusCode == http.StatusTooManyRequests:
		message = "Clerk rate limited this request. Wait before trying again."
		reason = "RATE_LIMITED"
		retryable = true
		next = "Wait for the provided retry delay or bounded backoff, then retry the authentication command."
	case requestErr != nil && requestErr.StatusCode >= 500:
		message = "Clerk authentication is temporarily unavailable. Try again later."
		reason = "SERVICE_UNAVAILABLE"
		retryable = true
		next = "Retry the same authentication command later."
	default:
		// Do not expose unknown provider response text or account details.
	}
	mapped := structuredExitError(1, message, "AUTH_ERROR", reason, next, retryable, providerRetryAfter)
	switch reason {
	case "BROWSER_AUTH_REQUIRED":
		mapped.action = browserAuthAction()
	case "INVALID_CODE":
		mapped.action = verifyCodeAction("")
	case "ACCOUNT_NOT_FOUND", "ACCOUNT_ALREADY_EXISTS", "EMAIL_ADDRESS_NOT_ACCEPTED", "INVALID_INPUT":
		mapped.action = authenticateAction()
	default:
		if retryable {
			mapped.action = authenticateAction()
		}
	}
	return mapped
}

func classifyCLIAuthHTTPError(err error, action string) *exitError {
	var httpErr *api.CLIAuthHTTPError
	if !errors.As(err, &httpErr) {
		return structuredExitError(1, "CLI authentication request failed", "CLI_AUTH_ERROR", "TRANSPORT_ERROR", action, true, 0)
	}
	message := "CLI authentication request failed. Try again."
	reason := "CLI_AUTH_ERROR"
	next := action
	retryable := false
	switch httpErr.StatusCode {
	case http.StatusUnauthorized:
		message = "CLI session is no longer valid. " + authMethodSuggestion
		reason = "SESSION_REJECTED"
		next = authMethodSuggestion
	case http.StatusTooManyRequests:
		message = "CLI authentication is rate limited. Wait before trying again."
		reason = "RATE_LIMITED"
		retryable = true
		next = "Wait for the provided retry delay or bounded backoff, then retry the authentication command."
	case http.StatusServiceUnavailable:
		message = "CLI authentication is temporarily unavailable. Try again later."
		reason = "SERVICE_UNAVAILABLE"
		retryable = true
		next = "Retry the authentication command later."
	}
	mapped := structuredExitError(1, message, "CLI_AUTH_ERROR", reason, next, retryable, httpErr.RetryAfterSeconds)
	if reason == "SESSION_REJECTED" {
		mapped.action = authenticateAction()
	} else if retryable {
		mapped.action = authenticateAction()
	}
	return mapped
}

func classifyAPIError(err error, status int) *exitError {
	return classifyAPIErrorWithKey(err, status, "")
}

func classifyAPIErrorWithKey(err error, status int, idempotencyKey string) *exitError {
	return classifyAPIErrorWithCredential(err, status, idempotencyKey, "")
}

func classifyAPIErrorWithCredential(err error, status int, idempotencyKey, credential string) *exitError {
	var apiErr *api.APIResponseError
	if !errors.As(err, &apiErr) {
		mapped := structuredExitError(1, "API request failed", "CLI_ERROR", "TRANSPORT_ERROR", "Retry the same request with --idempotency-key <same-value> if it was not accepted.", true, 0)
		mapped.idempotencyKey = idempotencyKey
		mapped.action = submissionRetryAction()
		return mapped
	}
	if api.IsJobPersistenceFailure(&apiErr.Response) {
		return classifyJobPersistenceFailure(&apiErr.Response)
	}
	code := apiErr.ErrorCode()
	message := "API request failed"
	reason := "API_ERROR"
	next := ""
	retryable := false
	retryAfter := 0
	if apiErr.Response.RetryAfterSeconds != nil {
		retryAfter = *apiErr.Response.RetryAfterSeconds
	}
	if config.IsAgentCredential(credential) && status == http.StatusUnauthorized {
		mapped := structuredExitError(1, "agent access token is expired or revoked. Renew the agent authorization through Auth.md at "+agentAuthURL, "CLI_ERROR", "AGENT_ACCESS_REJECTED", "Renew the agent authorization through Auth.md: "+agentAuthURL, false, retryAfter)
		mapped.serverCode = code
		return mapped
	}
	switch code {
	case api.ErrInvalidKey:
		message = "invalid credential. " + authMethodSuggestion + ". For automation with a permanent API key, use: ttsbuddy config set key <your-key>"
		reason = "SESSION_REJECTED"
		next = authMethodSuggestion
	case api.ErrInactiveSubscription:
		message = "subscription inactive. Reactivate at https://ttsbuddy.com/billing"
		reason = "SUBSCRIPTION_INACTIVE"
		next = "https://ttsbuddy.com/billing"
	case api.ErrNoAPIAccess:
		message = "your plan does not include API access. Check your plan or contact support."
		reason = "API_ACCESS_UNAVAILABLE"
		next = "https://ttsbuddy.com/billing"
	case api.ErrUsageLimitExceeded:
		message = "monthly TTS minutes exhausted. Upgrade at https://ttsbuddy.com/billing"
		reason = "QUOTA_EXCEEDED"
		next = "https://ttsbuddy.com/billing"
		if apiErr.Response.Error != nil {
			if details, ok := apiErr.Response.Error.Details.(map[string]interface{}); ok {
				if upgradeURL, ok := details["upgrade_url"].(string); ok && upgradeURL != "" {
					message = "monthly TTS minutes exhausted. Upgrade at " + upgradeURL
					next = upgradeURL
				}
			}
		}
	case api.ErrTextTooLong:
		message = "input exceeds 500,000 characters. Split into smaller chunks."
		reason = "INPUT_TOO_LONG"
		next = "Split the supplied text, then retry with a fresh idempotency key."
	case api.ErrInvalidRequest:
		message = "the TTS request was not accepted. Check the supplied input and options."
		reason = "INVALID_INPUT"
		next = "Correct the supplied input and options, then retry with a fresh idempotency key."
	case "UNSUPPORTED_VOICE":
		message = "the requested voice is unavailable. Choose a supported voice from ttsbuddy voices."
		reason = "VOICE_UNAVAILABLE"
		next = "Run ttsbuddy voices --json, choose a supported voice, then submit the original text with a fresh idempotency key."
	case "UNSUPPORTED_LANGUAGE":
		message = "the selected voice does not support the requested language or locale."
		reason = "VOICE_LANGUAGE_MISMATCH"
		next = "Run ttsbuddy voices --json, choose a voice for the requested language, then submit the original text with a fresh idempotency key."
	case api.ErrRateLimited:
		message = "rate limited. Please wait and try again."
		reason = "RATE_LIMITED"
		retryable = true
		next = "Wait for the provided retry delay or bounded backoff, then retry with --idempotency-key <same-value>."
	case api.ErrNotFound:
		message = "job not found. Check the job ID."
		reason = "JOB_NOT_FOUND"
	case api.ErrFileExpired:
		message = "audio file has expired. Submit a new request."
		reason = "AUDIO_EXPIRED"
		next = "Submit a new request with a fresh idempotency key."
	case api.ErrTTSProviderError, api.ErrInternalError:
		message = "TTS service error. Try again later."
		reason = "SERVICE_ERROR"
		retryable = true
		next = "Retry the same request with --idempotency-key <same-value>."
	case api.ErrForbidden:
		message = "access denied (HTTP 403). Check your subscription and API access at https://ttsbuddy.com/billing"
		reason = "API_ACCESS_UNAVAILABLE"
		next = "https://ttsbuddy.com/billing"
	default:
		if status == http.StatusTooManyRequests {
			message = "rate limited. Please wait and try again."
			reason = "RATE_LIMITED"
			retryable = true
			next = "Wait for the provided retry delay or bounded backoff, then retry with --idempotency-key <same-value>."
		} else if status >= 500 {
			message = "TTS service error. Try again later."
			reason = "SERVICE_ERROR"
			retryable = true
			next = "Retry the same request with --idempotency-key <same-value>."
		}
	}
	if apiErr.Response.Error != nil && api.NeedsNewIdempotencyKey(apiErr.Response.Error) {
		next = "Submit again with a fresh idempotency key (for example: --idempotency-key <new-value>)."
		retryable = false
	}
	exitCode := 1
	if code == api.ErrTextTooLong {
		exitCode = 2
	}
	mapped := structuredExitError(exitCode, message, "CLI_ERROR", reason, next, retryable, retryAfter)
	mapped.serverCode = code
	mapped.idempotencyKey = idempotencyKey
	switch reason {
	case "SESSION_REJECTED":
		mapped.action = authenticateAction()
	case "SUBSCRIPTION_INACTIVE", "API_ACCESS_UNAVAILABLE", "QUOTA_EXCEEDED":
		mapped.action = accountAction("https://ttsbuddy.com/billing")
		if reason == "QUOTA_EXCEEDED" && config.IsAgentCredential(credential) {
			mapped.msg = "monthly TTS minutes exhausted. Inspect agent billing status before continuing."
			mapped.nextAction = "Run ttsbuddy billing status to inspect quota and owner authorization; owner billing is available at https://ttsbuddy.com/billing."
			mapped.action = billingStatusAction("")
		}
	case "INPUT_TOO_LONG", "INVALID_INPUT":
		if idempotencyKey != "" {
			mapped.action = inputCorrectionAction()
		}
	case "RATE_LIMITED", "SERVICE_ERROR", "TRANSPORT_ERROR":
		if idempotencyKey != "" {
			mapped.action = submissionRetryAction()
		}
	}
	if apiErr.Response.Error != nil && api.NeedsNewIdempotencyKey(apiErr.Response.Error) {
		// The provider definitively rejected this identity; do not suggest
		// replaying it or expose it as an ambiguous recovery key.
		mapped.idempotencyKey = ""
	}
	if !mapped.retryable {
		mapped.idempotencyKey = ""
	}
	return mapped
}

// Handle protocol failures before transport retry logic. Only the caller's
// original ID is safe to expose or use for recovery.
func jobProtocolError(err error, jobID string, recoverJob func(string) *api.CLIAction) *exitError {
	if errors.Is(err, api.ErrJobEndpoint) {
		return structuredExitError(2, "invalid job API endpoint", "CLI_ERROR", "INVALID_CONFIGURATION", "Set api_url or TTSBUDDY_API_URL to the API endpoint without a job ID or fragment.", false, 0)
	}
	if !errors.Is(err, api.ErrJobIdentity) {
		return nil
	}
	if jobID == "" {
		return structuredExitError(1, "submission returned no usable job ID", "CLI_ERROR", "INVALID_RESPONSE", "Check the original request before submitting again.", false, 0)
	}
	mapped := structuredExitError(1, fmt.Sprintf("could not verify the response for job %s", jobID), "CLI_ERROR", "INVALID_RESPONSE", "Check the API endpoint before resuming the original job.", false, 0)
	mapped.action = recoverJob(jobID)
	return mapped
}

func classifySubmissionFailure(result api.RetryResult, interrupted bool, credential, interruptMessage string) *exitError {
	if mapped := jobProtocolError(result.Err, "", nil); mapped != nil {
		return mapped
	}
	// An API stop response is stronger evidence than a concurrent local cancel:
	// preserve the server's do-not-retry instruction and support request ID.
	if api.IsJobPersistenceFailure(result.Response) {
		return classifyAPIErrorWithCredential(result.Err, result.Status, result.EffectiveKey, credential)
	}
	// A new identity is a separate, potentially billable submission. Do not
	// expose an automatic retry action, even if cancellation raced the response.
	if result.RotationBlocked {
		mapped := classifyAPIErrorWithCredential(result.Err, result.Status, "", credential)
		mapped.reason = "NEW_REQUEST_REQUIRED"
		mapped.msg = "Submission stopped. Check the original request before starting a new billable job."
		mapped.nextAction = "Only for an intentional new submission, use a fresh idempotency key."
		mapped.action = nil
		mapped.retryable = false
		return mapped
	}
	if interrupted {
		if interruptMessage == "" {
			interruptMessage = "interrupted while submitting the request"
		}
		mapped := structuredExitError(130, interruptMessage, "CLI_ERROR", "REQUEST_INTERRUPTED", "Retry the same request with --idempotency-key <same-value>.", true, 0)
		mapped.idempotencyKey = result.EffectiveKey
		return mapped
	}
	return classifyAPIErrorWithCredential(result.Err, result.Status, result.EffectiveKey, credential)
}
