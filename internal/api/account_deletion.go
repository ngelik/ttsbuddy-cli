package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// DefaultAccountDeletionURL is the existing Clerk-authenticated deletion service.
const DefaultAccountDeletionURL = "https://hndrrtessqblbnkimjdw.supabase.co/functions/v1/delete-account"
const maxAccountDeletionBody = maxCLIAuthBody

var errInvalidReceipt = errors.New("invalid account deletion response; outcome is unknown")

var deletionUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var deletionErrorCode = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// AccountDeletionResponse contains only the service's public receipt fields.
// Success on a status read does not mean deletion completed; inspect State.
type AccountDeletionResponse struct {
	Success            bool   `json:"success"`
	State              string `json:"state,omitempty"`
	Retryable          bool   `json:"retryable"`
	PartialCleanup     bool   `json:"partial_cleanup"`
	ErrorCategory      string `json:"error_category,omitempty"`
	ErrorCode          string `json:"error_code,omitempty"`
	CorrelationID      string `json:"correlation_id,omitempty"`
	AppleAuthorization string `json:"apple_authorization,omitempty"`
	PendingCount       *int   `json:"pending_count,omitempty"`
	RetryAfterSeconds  *int   `json:"retry_after_seconds,omitempty"`
}

type AccountDeletionHTTPError struct{ StatusCode int }

func (e *AccountDeletionHTTPError) Error() string {
	return fmt.Sprintf("account deletion request failed with status %d", e.StatusCode)
}

type AccountDeletionClient CLIAuthClient

func NewAccountDeletionClient(endpoint, bearer, version string, allowCustom bool) (*AccountDeletionClient, error) {
	endpoint = cmp.Or(endpoint, DefaultAccountDeletionURL)
	if err := ValidateAccountDeletionURL(endpoint, allowCustom); err != nil {
		return nil, err
	}
	if strings.TrimSpace(bearer) == "" || strings.ContainsAny(bearer, " \t\r\n") ||
		len(bearer) >= 5 && oneOf(bearer[:5], "ttsb_", "ttsc_", "ttsa_") {
		return nil, errors.New("account deletion requires fresh Clerk verification")
	}
	client := &http.Client{Timeout: time.Minute, CheckRedirect: stopRedirect}
	return &AccountDeletionClient{client, endpoint, bearer, version}, nil
}

// ValidateAccountDeletionURL checks a destination before acquiring deletion proof.
func ValidateAccountDeletionURL(endpoint string, allowCustom bool) error {
	endpoint = cmp.Or(endpoint, DefaultAccountDeletionURL)
	parsed := accessURL(endpoint)
	if parsed == nil || parsed.ForceQuery || parsed.RawPath != "" {
		return errors.New("invalid account deletion URL")
	}
	if !allowCustom && endpoint != DefaultAccountDeletionURL {
		return errors.New("custom account deletion endpoint requires explicit opt in")
	}
	// The exact pinned Supabase URL is trusted independently of the speech API's host list.
	if config.CheckCredentialedAPIURL(endpoint, true) != nil {
		return errors.New("unsafe account deletion URL")
	}
	if !oneOf(parsed.Path, "/functions/v1/delete-account", "/v1/delete-account") {
		return errors.New("invalid account deletion endpoint path")
	}
	return nil
}

func (c *AccountDeletionClient) Status(ctx context.Context) (*AccountDeletionResponse, int, error) {
	return c.do(ctx, http.MethodGet, "", nil)
}

func (c *AccountDeletionClient) Delete(ctx context.Context, idempotencyKey string, appleManualFallback bool) (*AccountDeletionResponse, int, error) {
	if !deletionUUID.MatchString(idempotencyKey) {
		return nil, 0, errors.New("account deletion requires a UUID idempotency key")
	}
	body, err := jsonBody(struct {
		IdempotencyKey      string `json:"idempotency_key"`
		AppleManualFallback bool   `json:"apple_manual_fallback_confirmed,omitempty"`
	}{idempotencyKey, appleManualFallback})
	if err != nil {
		return nil, 0, errors.New("creating account deletion request")
	}
	return c.do(ctx, http.MethodDelete, idempotencyKey, body)
}

func (c *AccountDeletionClient) do(ctx context.Context, method, key string, body io.Reader) (*AccountDeletionResponse, int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := bearerRequest(ctx, method, c.url, body, c.bearer, c.version)
	if err != nil {
		return nil, 0, errors.New("creating account deletion request")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Idempotency-Key", key)
		// Do not let net/http replay a destructive request on a reused connection.
		req.GetBody = nil
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, fmt.Errorf("account deletion request interrupted: %w", ctx.Err())
		}
		return nil, 0, errors.New("sending account deletion request; outcome is unknown")
	}
	defer closeBody(resp.Body)
	status := resp.StatusCode
	data, err := readBounded(resp.Body, maxAccountDeletionBody)
	if err != nil || len(data) > maxAccountDeletionBody {
		return nil, status, errInvalidReceipt
	}
	r, err := parseAccountDeletionResponse(data, method, status)
	if err == nil && r.State != "none" {
		if status != http.StatusOK {
			err = &AccountDeletionHTTPError{status}
		} else if method == http.MethodDelete && r.State != "completed" {
			err = errors.New("account deletion is incomplete")
		}
	}
	return r, status, err
}

func parseAccountDeletionResponse(data []byte, method string, status int) (*AccountDeletionResponse, error) {
	var r AccountDeletionResponse
	// Match exact field names. Even ignored fields must be unique.
	fields := map[string]any{
		"success": &r.Success, "state": &r.State, "retryable": &r.Retryable, "partial_cleanup": &r.PartialCleanup,
		"error_category": &r.ErrorCategory, "error_code": &r.ErrorCode, "correlation_id": &r.CorrelationID,
		"apple_authorization": &r.AppleAuthorization, "pending_count": &r.PendingCount, "retry_after_seconds": &r.RetryAfterSeconds,
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, errInvalidReceipt
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		var raw json.RawMessage
		if err != nil || !ok || seen[key] || d.Decode(&raw) != nil {
			return nil, errInvalidReceipt
		}
		seen[key] = true
		if dst := fields[key]; dst != nil && (string(raw) == "null" || json.Unmarshal(raw, dst) != nil) {
			return nil, errInvalidReceipt
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, errInvalidReceipt
	}
	if _, err := d.Token(); err != io.EOF || !seen["success"] || r.Success != (status == http.StatusOK) {
		return nil, errInvalidReceipt
	}
	if !oneOf(r.State, "", "none", "requested", "running", "failed", "completed") ||
		!oneOf(r.ErrorCategory, "", "authentication", "reverification_required", "stripe_cancellation", "apple_token_revocation",
			"provider_object_deletion", "provider_task_unknown", "database_cleanup", "clerk_deletion", "unknown") ||
		r.Success && (r.State == "" || r.CorrelationID == "") ||
		r.ErrorCode != "" && !deletionErrorCode.MatchString(r.ErrorCode) ||
		r.CorrelationID != "" && !deletionUUID.MatchString(r.CorrelationID) ||
		r.PendingCount != nil && *r.PendingCount < 0 ||
		r.RetryAfterSeconds != nil && (*r.RetryAfterSeconds < 1 || *r.RetryAfterSeconds > 300) {
		return nil, errInvalidReceipt
	}
	hasError := r.Retryable || r.ErrorCategory != "" || r.ErrorCode != ""
	if r.State == "completed" {
		if !r.Success || hasError || r.PendingCount != nil || r.RetryAfterSeconds != nil ||
			!oneOf(r.AppleAuthorization, "not_linked", "revoked", "already_revoked_by_apple", "manual_action_required") {
			return nil, errInvalidReceipt
		}
	} else if r.AppleAuthorization != "" {
		return nil, errInvalidReceipt
	}
	if r.State == "none" && (method != http.MethodGet || status != http.StatusNotFound || r.PartialCleanup || hasError || r.CorrelationID != "") {
		return nil, errInvalidReceipt
	}
	return &r, nil
}
