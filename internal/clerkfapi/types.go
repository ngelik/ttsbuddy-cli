package clerkfapi

import (
	"errors"
	"fmt"
	"strings"
)

var (
	errSignupEmailExists     = errors.New("that email is already registered")
	errBrowserAuthRequired   = errors.New("clerk authentication requires browser authentication")
	errSignupBrowserFallback = fmt.Errorf("%w: signup", errBrowserAuthRequired)
	errPendingSessionTask    = errors.New("pending session task blocks CLI login")
	errEmailCodeExpired      = errors.New("email code expired")
	errEmailCodeIncorrect    = errors.New("email code incorrect")
)

// Keep provider details out of browser handoff messages.
type browserRequiredError struct{ message string }

func (e *browserRequiredError) Error() string { return e.message }
func (e *browserRequiredError) Is(target error) bool {
	return target == errBrowserAuthRequired
}

func browserRequiredWithMessage(message string) error {
	return &browserRequiredError{message}
}

func IsSignupEmailExists(err error) bool { return errors.Is(err, errSignupEmailExists) }

func IsSignupBrowserFallback(err error) bool { return errors.Is(err, errSignupBrowserFallback) }

func IsBrowserAuthRequired(err error) bool { return errors.Is(err, errBrowserAuthRequired) }

func IsEmailCodeExpired(err error) bool   { return errors.Is(err, errEmailCodeExpired) }
func IsEmailCodeIncorrect(err error) bool { return errors.Is(err, errEmailCodeIncorrect) }

func isPendingSessionTask(err error) bool { return errors.Is(err, errPendingSessionTask) }

type SignInState string

const (
	SignInNeedsFirstFactor  SignInState = "needs_first_factor"
	SignInNeedsSecondFactor SignInState = "needs_second_factor"
	SignInNeedsClientTrust  SignInState = "needs_client_trust"
	SignInNeedsNewPassword  SignInState = "needs_new_password"
	SignInComplete          SignInState = "complete"
)

type SignUpState string

const (
	SignUpMissingRequirements SignUpState = "missing_requirements"
	SignUpComplete            SignUpState = "complete"
)

type Challenge struct{ SignInID, EmailAddressID string }

type SignUpChallenge struct {
	SignUpID string
}

type SessionProof struct{ Token, SessionID string }

type flowError struct {
	stage string
	err   error
}

func (e *flowError) Error() string { return e.err.Error() }
func (e *flowError) Unwrap() error { return e.err }

func wrapFlowError(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &flowError{stage, err}
}

func FailureStage(err error) string {
	if flow, ok := errors.AsType[*flowError](err); ok {
		return flow.stage
	}
	return ""
}

// Return only recognized codes for diagnostics.
func FailureCode(err error) string {
	requestErr, ok := errors.AsType[*RequestError](err)
	if !ok {
		return ""
	}
	code := strings.ToLower(strings.TrimSpace(requestErr.Code))
	switch code {
	case "captcha_required", "client_trust_required", "email_address_exists",
		"email_exists", "form_code_expired", "form_code_incorrect",
		"form_code_invalid", "form_email_address_blocked", "form_identifier_exists",
		"form_identifier_not_found", "form_param_format_invalid", "form_param_missing",
		"identifier_exists", "legal_acceptance_required", "legal_accepted_required",
		"mfa_required", "multi_factor_required", "needs_client_trust",
		"needs_new_password", "needs_second_factor", "new_password_required",
		"rate_limit_exceeded", "second_factor_required", "too_many_requests":
		return code
	}
	return ""
}

const APIVersion = "2026-05-12"

type RequestError struct {
	StatusCode        int
	RetryAfterSeconds int
	RequestID         string
	Code              string
}

func (e *RequestError) Error() string {
	switch e.StatusCode {
	case 429:
		return "Clerk request was rate limited"
	case 401:
		return "Clerk request was rejected"
	case 403:
		return "Clerk request was forbidden"
	default:
		if e.StatusCode >= 500 {
			return "Clerk request failed"
		}
		return fmt.Sprintf("Clerk request returned status %d", e.StatusCode)
	}
}

type signInResponse struct {
	ID                    string                `json:"id"`
	Status                SignInState           `json:"status"`
	CreatedSessionID      string                `json:"created_session_id"`
	SupportedFirstFactors []firstFactorResponse `json:"supported_first_factors"`
	CurrentTask           *sessionTaskResponse  `json:"current_task"`
	Tasks                 []sessionTaskResponse `json:"tasks"`
}

type signUpResponse struct {
	ID               string              `json:"id"`
	Status           SignUpState         `json:"status"`
	RequiredFields   []string            `json:"required_fields"`
	MissingFields    []string            `json:"missing_fields"`
	UnverifiedFields []string            `json:"unverified_fields"`
	Verifications    signUpVerifications `json:"verifications"`
	CreatedSessionID string              `json:"created_session_id"`
}

type signUpVerifications struct {
	EmailAddress *signUpVerification `json:"email_address"`
}

type signUpVerification struct {
	NextAction          string   `json:"next_action"`
	SupportedStrategies []string `json:"supported_strategies"`
}

type firstFactorResponse struct {
	Strategy       string `json:"strategy"`
	EmailAddressID string `json:"email_address_id"`
}

type sessionResponse struct {
	ID          string                `json:"id"`
	Status      string                `json:"status"`
	CurrentTask *sessionTaskResponse  `json:"current_task"`
	Tasks       []sessionTaskResponse `json:"tasks"`
}

type sessionTaskResponse struct {
	Key string `json:"key"`
}

type sessionTokenResponse struct {
	JWT string `json:"jwt"`
}

type clerkEnvelope struct {
	Response  []byte               `json:"-"`
	RequestID string               `json:"request_id"`
	Errors    []clerkErrorResponse `json:"errors"`
	JWT       string               `json:"jwt"`
}

type clerkErrorResponse struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	LongMessage string `json:"long_message"`
}
