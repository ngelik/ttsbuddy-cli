package cmd

import (
	"cmp"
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
	code := cmp.Or(err.errorCode, "CLI_ERROR")
	payload := api.NewCLIErrorWithRecovery(code, err.msg, err.reason, err.nextAction, err.retryable, err.retryAfterSeconds)
	payload.Error.ServerCode = err.serverCode
	payload.Error.Action = err.action
	payload.Error.HumanActionRequired = billingOwnerRequired(err.reason) || err.reason == manualReview ||
		err.reason == "BROWSER_AUTH_REQUIRED" || err.reason == "JOB_PERSISTENCE_FAILED" || err.reason == "NEW_REQUEST_REQUIRED"
	payload.Error.IdempotencyKey = err.idempotencyKey
	payload.Error.Details = err.details
	return payload
}

func classifyJobPersistenceFailure(response *api.TTSResponse) *exitError {
	const stop = "Do not retry or rotate the idempotency key. Contact support@ttsbuddy.com"
	mapped := cliError(1, "The TTS service could not confirm this job's saved state. "+stop+".",
		"JOB_PERSISTENCE_FAILED", stop+" and provide the request ID if available.", false)
	mapped.serverCode = api.ErrInternalError
	if response != nil && response.Meta != nil {
		if id := response.Meta.RequestID; validRequestID(id) {
			mapped.msg += " Provide request ID " + id + "."
			mapped.nextAction = stop + " with request_id " + id + "."
			mapped.details = map[string]any{"request_id": id}
		}
	}
	return mapped
}

// validRequestID accepts canonical RFC UUIDs only. Error responses may contain
// arbitrary text; never include an unvalidated value in user-facing guidance.
func validRequestID(value string) bool {
	return canonicalRequestID.MatchString(value)
}

const waitToRetry = "Wait for the provided retry delay or bounded backoff, then retry "
const authBackoff = waitToRetry + "the authentication command."

func classifyClerkAuthError(err error, signup bool) *exitError {
	start := emailStartCommand(signup)
	out := emailFailure("email authentication failed", "AUTH_FAILED", authMethodSuggestion)
	if err == nil {
		return out
	}
	out.msg += ". " + authMethodSuggestion

	status := 0
	var req *clerkfapi.RequestError
	if errors.As(err, &req) && req != nil {
		status = req.StatusCode
		out.msg, out.reason = req.Error(), "AUTH_PROVIDER_ERROR"
		if delay := req.RetryAfterSeconds; delay >= 1 && delay <= 300 {
			out.retryAfterSeconds = delay
		}
	}

	// A flow error takes precedence over any wrapped provider code.
	code := clerkfapi.FailureCode(err)
	browserStep := "sign-in"
	switch {
	case clerkfapi.IsSignupEmailExists(err):
		code = "email_exists"
	case clerkfapi.IsSignupBrowserFallback(err):
		code, browserStep = "browser", "signup"
	case clerkfapi.IsBrowserAuthRequired(err):
		code = "browser"
	case clerkfapi.IsEmailCodeExpired(err):
		code = "form_code_expired"
	case clerkfapi.IsEmailCodeIncorrect(err):
		code = "form_code_incorrect"
	}

	switch code {
	case "form_identifier_exists", "identifier_exists", "email_address_exists", "email_exists":
		out.reason, out.nextAction = "ACCOUNT_ALREADY_EXISTS", signInCommand
		out.msg = "An account already exists for this email. " + authMethodSuggestion + ". For structured login, run: " + signInCommand
	case "form_identifier_not_found":
		out.reason, out.nextAction = "ACCOUNT_NOT_FOUND", signUpCommand
		out.msg = "No TTS Buddy account was found for this email. To create one, run: ttsbuddy auth email --signup. Structured automation: " + signUpCommand
	case "form_email_address_blocked":
		out.reason = "EMAIL_ADDRESS_NOT_ACCEPTED"
		out.msg = signupEmailAddressBlockedMessage + ". Or run: ttsbuddy auth browser"
	case "form_param_format_invalid", "form_param_missing":
		out.reason, out.nextAction = "INVALID_INPUT", start
		out.msg = "the supplied authentication input was not accepted. Check the provided values and try again."
		if req != nil {
			out.msg = req.Error() + ": " + out.msg
		}
	case "form_code_expired":
		out.reason, out.nextAction = "CODE_EXPIRED", start
		out.msg = "The email code expired. Start a new email authentication challenge."
		return out
	case "form_code_incorrect", "form_code_invalid":
		out.reason, out.retryable = "INVALID_CODE", true
		out.msg = "The email code was incorrect. Retry the same challenge, or start a new one if needed."
		out.nextAction = verifyCommand("<id>")
		out.action = verifyCodeAction("")
		return out
	case "browser", "captcha_required", "legal_acceptance_required", "legal_accepted_required", "mfa_required",
		"multi_factor_required", "second_factor_required", "needs_second_factor", "client_trust_required",
		"needs_client_trust", "new_password_required", "needs_new_password":
		out.reason, out.nextAction = "BROWSER_AUTH_REQUIRED", "ttsbuddy auth browser"
		out.msg = "This " + browserStep + " needs a browser step. Run: " + out.nextAction
		out.action = browserAuthAction()
		return out
	default:
		switch {
		case code == "rate_limit_exceeded" || code == "too_many_requests" || status == http.StatusTooManyRequests:
			out.reason, out.nextAction = "RATE_LIMITED", authBackoff
			out.msg = "Clerk rate limited this request. Wait before trying again."
		case status >= 500:
			out.reason, out.nextAction = "SERVICE_UNAVAILABLE", "Retry the same authentication command later."
			out.msg = "Clerk authentication is temporarily unavailable. Try again later."
		default:
			return out
		}
		out.retryable = true
	}
	out.action = authenticateAction()
	return out
}

func classifyCLIAuthHTTPError(err error, action string) *exitError {
	var httpErr *api.CLIAuthHTTPError
	if !errors.As(err, &httpErr) {
		return structuredExitError(1, "CLI authentication request failed", "CLI_AUTH_ERROR", "TRANSPORT_ERROR", action, true, 0)
	}
	mapped := structuredExitError(1, "CLI authentication request failed. Try again.",
		"CLI_AUTH_ERROR", "CLI_AUTH_ERROR", action, false, httpErr.RetryAfterSeconds)
	switch httpErr.StatusCode {
	case http.StatusUnauthorized:
		mapped.msg = "CLI session is no longer valid. " + authMethodSuggestion
		mapped.reason, mapped.nextAction = "SESSION_REJECTED", authMethodSuggestion
	case http.StatusTooManyRequests:
		mapped.msg = "CLI authentication is rate limited. Wait before trying again."
		mapped.reason, mapped.nextAction, mapped.retryable = "RATE_LIMITED", authBackoff, true
	case http.StatusServiceUnavailable:
		mapped.msg = "CLI authentication is temporarily unavailable. Try again later."
		mapped.reason, mapped.nextAction, mapped.retryable = "SERVICE_UNAVAILABLE", "Retry the authentication command later.", true
	default:
		return mapped
	}
	mapped.action = authenticateAction()
	return mapped
}

func classifyAPIError(err error, status int) *exitError {
	return classifyAPIErrorWithKey(err, status, "")
}

func classifyAPIErrorWithKey(err error, status int, idempotencyKey string) *exitError {
	return classifyAPIErrorWithCredential(err, status, idempotencyKey, "")
}

const retrySameRequest = "Retry the same request with --idempotency-key <same-value>"
const agentRejected = "agent access token is expired or revoked"
const renewAgent = "Renew the agent authorization through Auth.md: " + agentAuthURL
const billingPage = "https://ttsbuddy.com/billing"

const voiceRetry = ", then submit the original text with a fresh idempotency key."
const voiceSelection = "Run ttsbuddy voices --json, choose a "

var apiGuidance = map[string]struct{ reason, message, next string }{
	api.ErrInvalidKey: {
		"SESSION_REJECTED",
		"invalid credential. " + authMethodSuggestion + ". For automation with a permanent API key, use: ttsbuddy config set key <your-key>",
		authMethodSuggestion,
	},
	api.ErrInactiveSubscription: {
		"SUBSCRIPTION_INACTIVE",
		"subscription inactive. Reactivate at " + billingPage,
		billingPage,
	},
	api.ErrNoAPIAccess: {
		"API_ACCESS_UNAVAILABLE",
		"your plan does not include API access. Check your plan or contact support.",
		billingPage,
	},
	api.ErrUsageLimitExceeded: {
		"QUOTA_EXCEEDED",
		"monthly TTS minutes exhausted. Upgrade at " + billingPage,
		billingPage,
	},
	api.ErrTextTooLong: {
		"INPUT_TOO_LONG",
		"input exceeds 500,000 characters. Split into smaller chunks.",
		"Split the supplied text, then retry with a fresh idempotency key.",
	},
	"INVALID_SPEECH_EDITS":     {"INVALID_SPEECH_EDITS", "Invalid speech controls. Check edit offsets, pitch and supported combinations.", "Run ttsbuddy speak --help and correct the request before submitting."},
	"SPEECH_EDITS_UNAVAILABLE": {"SPEECH_EDITS_UNAVAILABLE", "These speech controls require a supported voice and direct account text.", "Run ttsbuddy capabilities --json and check the selected voice."},
	"IDEMPOTENCY_CONFLICT":     {"IDEMPOTENCY_CONFLICT", "This key belongs to a different request.", "Recover the original job. Only use a fresh key for an intentional new recording."},
	api.ErrInvalidRequest: {
		"INVALID_INPUT",
		"the TTS request was not accepted. Check the supplied input and options.",
		"Correct the supplied input and options, then retry with a fresh idempotency key.",
	},
	"UNSUPPORTED_VOICE": {
		"VOICE_UNAVAILABLE",
		"the requested voice is unavailable. Choose a supported voice from ttsbuddy voices.",
		voiceSelection + "supported voice" + voiceRetry,
	},
	"UNSUPPORTED_LANGUAGE": {
		"VOICE_LANGUAGE_MISMATCH",
		"the selected voice does not support the requested language or locale.",
		voiceSelection + "voice for the requested language" + voiceRetry,
	},
	api.ErrRateLimited: {
		"RATE_LIMITED",
		"rate limited. Please wait and try again.",
		waitToRetry + "with --idempotency-key <same-value>.",
	},
	api.ErrNotFound: {
		"JOB_NOT_FOUND",
		"job not found. Check the job ID.",
		"",
	},
	api.ErrFileExpired: {
		"AUDIO_EXPIRED",
		"audio file has expired. Submit a new request.",
		freshSubmission,
	},
	api.ErrTTSProviderError: {
		"SERVICE_ERROR",
		"TTS service error. Try again later.",
		retrySameRequest + ".",
	},
	api.ErrForbidden: {
		"API_ACCESS_UNAVAILABLE",
		"access denied (HTTP 403). Check your subscription and API access at " + billingPage,
		billingPage,
	},
}

func classifyAPIErrorWithCredential(err error, status int, idempotencyKey, credential string) *exitError {
	var apiErr *api.APIResponseError
	if !errors.As(err, &apiErr) {
		mapped := cliError(1, "API request failed", "TRANSPORT_ERROR", retrySameRequest+" if it was not accepted.", true)
		mapped.idempotencyKey = idempotencyKey
		mapped.action = submissionRetryAction()
		return mapped
	}
	response := &apiErr.Response
	if api.IsJobPersistenceFailure(response) {
		return classifyJobPersistenceFailure(response)
	}
	code := apiErr.ErrorCode()
	guidance, known := apiGuidance[code]
	if !known {
		switch {
		case code == api.ErrInternalError || status >= 500:
			guidance = apiGuidance[api.ErrTTSProviderError]
		case status == http.StatusTooManyRequests:
			guidance = apiGuidance[api.ErrRateLimited]
		default:
			guidance.reason, guidance.message = "API_ERROR", "API request failed"
		}
	}
	mapped := cliError(1, guidance.message, guidance.reason, guidance.next, false)
	mapped.serverCode = code
	if delay := response.RetryAfterSeconds; delay != nil {
		mapped.retryAfterSeconds = *delay
	}
	agent := config.IsAgentCredential(credential)
	if agent && status == http.StatusUnauthorized {
		mapped.reason, mapped.nextAction = "AGENT_ACCESS_REJECTED", renewAgent
		mapped.msg = agentRejected + ". Renew the agent authorization through Auth.md at " + agentAuthURL
		return mapped
	}
	switch mapped.reason {
	case "SESSION_REJECTED":
		mapped.action = authenticateAction()
	case "QUOTA_EXCEEDED":
		if agent {
			mapped.msg = "monthly TTS minutes exhausted. Inspect agent billing status before continuing."
			mapped.nextAction = "Run ttsbuddy billing status to inspect quota and owner authorization; owner billing is available at " + billingPage + "."
			mapped.action = billingStatusAction("")
			return mapped
		}
		details, _ := response.Error.Details.(map[string]any)
		if upgrade, _ := details["upgrade_url"].(string); upgrade != "" {
			mapped.msg, mapped.nextAction = "monthly TTS minutes exhausted. Upgrade at "+upgrade, upgrade
		}
		fallthrough
	case "SUBSCRIPTION_INACTIVE", "API_ACCESS_UNAVAILABLE":
		mapped.action = accountAction(billingPage)
	case "INPUT_TOO_LONG", "INVALID_INPUT":
		if code == api.ErrTextTooLong {
			mapped.code = 2
		}
		if idempotencyKey != "" {
			mapped.action = inputCorrectionAction()
		}
	case "RATE_LIMITED", "SERVICE_ERROR":
		mapped.retryable = true
		mapped.idempotencyKey = idempotencyKey
		if idempotencyKey != "" {
			mapped.action = submissionRetryAction()
		}
	}
	if api.NeedsNewIdempotencyKey(response.Error) {
		mapped.retryable, mapped.idempotencyKey = false, ""
		mapped.nextAction = "Submit again with a fresh idempotency key (for example: --idempotency-key <new-value>)."
	}
	return mapped
}

// Handle protocol failures before transport retry logic. Only the caller's
// original ID is safe to expose or use for recovery.
func jobProtocolError(err error, jobID string, recoverJob func(string) *api.CLIAction) *exitError {
	if errors.Is(err, api.ErrJobEndpoint) {
		return cliError(2, "invalid job API endpoint", "INVALID_CONFIGURATION", "Set api_url or TTSBUDDY_API_URL to the API endpoint without a job ID or fragment.", false)
	}
	if !errors.Is(err, api.ErrJobIdentity) {
		return nil
	}
	if jobID == "" {
		return cliError(1, "submission returned no usable job ID", "INVALID_RESPONSE", "Check the original request before submitting again.", false)
	}
	mapped := cliError(1, fmt.Sprintf("could not verify the response for job %s", jobID), "INVALID_RESPONSE", "Check the API endpoint before resuming the original job.", false)
	mapped.action = recoverJob(jobID)
	return mapped
}

func classifySubmissionFailure(result api.RetryResult, interrupted bool, credential, interruptMessage string) *exitError {
	if mapped := jobProtocolError(result.Err, "", nil); mapped != nil {
		return mapped
	}
	// A stop from the server overrides cancellation and key rotation.
	stop := api.IsJobPersistenceFailure(result.Response)
	if !stop && interrupted && !result.RotationBlocked {
		message := cmp.Or(interruptMessage, "interrupted while submitting the request")
		mapped := cliError(130, message, "REQUEST_INTERRUPTED", retrySameRequest+".", true)
		mapped.idempotencyKey = result.EffectiveKey
		return mapped
	}
	mapped := classifyAPIErrorWithCredential(result.Err, result.Status, result.EffectiveKey, credential)
	if !stop && result.RotationBlocked {
		// A new key could incur another charge. Never suggest an automatic retry.
		mapped.reason = "NEW_REQUEST_REQUIRED"
		mapped.msg = "Submission stopped. Check the original request before starting a new billable job."
		mapped.nextAction = "Only for an intentional new submission, use a fresh idempotency key."
		mapped.action, mapped.retryable, mapped.idempotencyKey = nil, false, ""
	}
	return mapped
}

func cliError(code int, message, reason, next string, retryable bool) *exitError {
	return structuredExitError(code, message, "CLI_ERROR", reason, next, retryable, 0)
}
