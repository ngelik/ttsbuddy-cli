package cmd

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/clerkfapi"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/spf13/cobra"
)

const deletionWarning = "Account deletion permanently removes cloud files, credentials and identity, and cancels subscriptions. Local downloaded files remain."
const deletionRecovery = "Use account delete status with the same challenge ID and config directory. Retry only with account delete confirm and the same confirmation. If proof expired, start again with the same email; if the account is gone, contact support@ttsbuddy.com with the request ID."

func init() {
	account := accessGroup("account", "Manage your TTS Buddy account")
	deletion := accessGroup("delete", "Permanently delete an account using fresh email verification")
	deletion.Long = deletionWarning + "\n\nStart with: account delete start --email <address> --json\nThen: account delete confirm --challenge-id <id> --confirm-email <address> --code-stdin --yes --json\nSpeech keys and saved CLI sessions do not authorize deletion."
	start := newCommand("start", "Prepare fresh email verification for deletion", noArgs, runDeletionStart)
	start.Flags().String("email", "", "existing account email address")
	confirm := newCommand("confirm", "Verify and explicitly submit or retry permanent deletion", rejectPositionalAuthCode, runDeletionConfirm)
	confirm.Long = deletionWarning
	confirm.Flags().String("confirm-email", "", "exact email address used by start")
	confirm.Flags().Bool("yes", false, "acknowledge permanent account deletion and subscription cancellation")
	confirm.Flags().Bool("code-stdin", false, codeStdinHelp)
	confirm.Flags().Bool("apple-manual-fallback-confirmed", false, "confirm you will manually revoke Sign in with Apple if automatic revocation is unavailable")
	status := newCommand("status", "Read deletion status without submitting deletion", noArgs, runDeletionStatus)
	status.Flags().Bool("code-stdin", false, "verify a fresh prepared code through stdin before GET-only status recovery")
	cancel := newCommand("cancel", "Revoke and remove an unused deletion challenge", noArgs, runDeletionCancel)
	for _, c := range []*cobra.Command{confirm, status, cancel} {
		c.Flags().String("challenge-id", "", "challenge ID returned by account delete start")
	}
	deletion.AddCommand(start, confirm, status, cancel)
	account.AddCommand(deletion)
	rootCmd.AddCommand(account)
}

func boolFlag(c *cobra.Command, name string) bool {
	value, _ := c.Flags().GetBool(name)
	return value
}

func deletionError(code int, reason, message string) *exitError {
	return structuredExitError(code, message, "ACCOUNT_DELETION_ERROR", reason, deletionRecovery, false, 0)
}

func deletionFailure(reason, message string) *exitError {
	return deletionError(1, reason, message)
}
func deletionSettings(c *cobra.Command) (string, string, error) {
	if c.Flags().Changed("key") {
		return "", "", deletionError(2, "INVALID_ARGUMENT", "--key cannot authorize account deletion")
	}
	if resolvedCfg == nil {
		return "", "", deletionFailure("INVALID_CONFIGURATION", "configuration unavailable")
	}
	if err := checkEmailConfigDirectory(); err != nil {
		return "", "", err
	}
	endpoint := cmp.Or(strings.TrimSpace(os.Getenv("TTSBUDDY_ACCOUNT_DELETION_URL")), api.DefaultAccountDeletionURL)
	if err := api.ValidateAccountDeletionURL(endpoint, resolvedCfg.AllowCustomAPIURL); err != nil {
		return "", "", deletionFailure("INVALID_CONFIGURATION", "account deletion endpoint is invalid or untrusted")
	}
	if err := checkClerkEndpoint(); err != nil {
		return "", "", deletionFailure("INVALID_CONFIGURATION", "authentication endpoint is invalid or untrusted")
	}
	origin, err := authOrigin(resolvedCfg.ClerkFrontendAPIURL)
	if err != nil {
		return "", "", deletionFailure("INVALID_CONFIGURATION", "authentication origin is invalid")
	}
	return origin, endpoint, nil
}

func deletionLock() (*config.LoginLock, error) {
	l, err := config.AcquireLoginLock()
	if err != nil {
		return nil, deletionFailure("AUTH_IN_PROGRESS", "another authentication operation is running")
	}
	return l, nil
}
func deletionState() (*config.PendingDeletion, error) {
	s, err := config.LoadPendingDeletion()
	if err != nil {
		return nil, deletionFailure("PENDING_STATE_INVALID", "protected deletion state could not be read")
	}
	return s, nil
}
func loadDeletion(id, origin, endpoint string) (*config.PendingDeletion, error) {
	s, err := deletionState()
	if err != nil {
		return nil, err
	}
	if s == nil || s.ChallengeID != id {
		return nil, deletionFailure("CHALLENGE_NOT_FOUND", "deletion challenge was not found in this config directory")
	}
	if s.ClerkOrigin != origin || s.Endpoint != endpoint {
		return nil, deletionFailure("AUTH_ORIGIN_MISMATCH", "restore the exact original Clerk origin and deletion endpoint")
	}
	return s, nil
}
func saveDeletion(s *config.PendingDeletion) error {
	if config.SavePendingDeletion(*s) != nil {
		return deletionFailure("PENDING_STATE_UNAVAILABLE", "could not securely persist deletion recovery state; inspect the saved request ID and contact support if a request was submitted")
	}
	return nil
}
func deletionID(c *cobra.Command) (string, error) {
	id, _ := c.Flags().GetString("challenge-id")
	if !config.IsPendingAuthID(id) {
		return "", deletionError(2, "INVALID_ARGUMENT", "--challenge-id must be the ID returned by account delete start")
	}
	return id, nil
}

func deletionResult(s *config.PendingDeletion, source string) map[string]any {
	done := s.State == "completed"
	result := map[string]any{
		"success": done, "deleted": done, "state": s.State, "challenge_id": s.ChallengeID,
		"source": source, "request_id": s.RequestID, "correlation_id": s.CorrelationID,
	}
	if done {
		result["apple_authorization"] = s.AppleAuthorization
		result["verified_at"] = accessTime(s.CompletedAt)
		result["local_credentials"] = "preserved; ownership is not recorded"
	} else {
		result["next_action"] = deletionRecovery
	}
	return result
}
func outputDeletion(result map[string]any) error {
	if flagJSON {
		return writeCompactJSON(result)
	}
	return display.PrintJSON(result)
}
func renderDeletionChallenge(s *config.PendingDeletion) error {
	result := deletionResult(s, "local_continuation")
	result["success"] = true
	result["deleted"] = false
	result["expires_at"] = accessTime(s.ExpiresAt)
	result["expiry_scope"] = "cli_continuation_deadline"
	result["warning"] = deletionWarning
	result["next_action"] = fmt.Sprintf("ttsbuddy account delete confirm --challenge-id %s --confirm-email <exact-prepared-email> --code-stdin --yes --json", s.ChallengeID)
	return outputDeletion(result)
}

func runDeletionStart(c *cobra.Command, _ []string) error {
	email, _ := c.Flags().GetString("email")
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return deletionError(2, "INVALID_ARGUMENT", "--email must be an existing account email address")
	}
	return continueDeletion(c, "start", email)
}

func prepareDeletion(c *cobra.Command, old *config.PendingDeletion, email, origin, endpoint string) error {
	if old != nil {
		if old.Email != email || old.ClerkOrigin != origin || old.Endpoint != endpoint {
			return deletionFailure("CHALLENGE_CONFLICT", "existing deletion recovery state belongs to a different email or endpoint; use its original configuration")
		}
		if old.State == "completed" {
			// Retain the old receipt until the new challenge is safely persisted.
			old = nil
		} else if old.ExpiresAt.After(time.Now()) && (old.Proof == "" || old.ProofExpiresAt.After(time.Now())) {
			return renderDeletionChallenge(old)
		}
	}
	clerk, err := newEmailClient()
	if err != nil {
		return deletionFailure("INVALID_CONFIGURATION", "authentication is unavailable")
	}
	preserved := false
	defer releaseEmailClient(clerk, &preserved, false)
	if old != nil && old.NativeClientToken != "" {
		if restored, revoked := cleanupChallenge(c.Context(), old.NativeClientToken); restored && !revoked {
			return deletionFailure("AUTH_CLEANUP_FAILED", "could not revoke expired temporary authentication; recovery state retained")
		}
	}
	challenge, err := clerk.StartEmailCode(c.Context(), email)
	if err != nil {
		return deletionFailure("AUTH_FAILED", "could not prepare existing-account email verification; no account was created")
	}
	token, err := clerk.ExportNativeClientToken()
	if err != nil {
		return deletionFailure("AUTH_FAILED", "authentication continuation unavailable")
	}
	id, err := config.NewPendingAuthID()
	if err != nil {
		return deletionFailure("AUTH_FAILED", "could not prepare challenge ID")
	}
	now := time.Now().UTC()
	s := &config.PendingDeletion{
		Version: config.PendingDeletionVersion, ChallengeID: id, Email: email,
		CreatedAt: now, ExpiresAt: now.Add(config.PendingAuthTTL), ClerkOrigin: origin, Endpoint: endpoint,
		SignInID: challenge.SignInID, EmailAddressID: challenge.EmailAddressID,
		NativeClientToken: token, State: "verification_required",
	}
	if old != nil && old.Submitted {
		s.ChallengeID, s.Submitted, s.OwnerID = old.ChallengeID, true, old.OwnerID
		s.RequestID, s.CorrelationID = old.RequestID, old.CorrelationID
	}
	if err = saveDeletion(s); err != nil {
		return err
	}
	preserved = true
	return renderDeletionChallenge(s)
}

// The service authenticates this proof. Only bind owner and expiry locally.
func deletionProofIdentity(token string) (string, time.Time, error) {
	invalid := errors.New("invalid session proof")
	parts := strings.SplitN(token, ".", 4)
	if len(parts) != 3 || len(token) > 8192 {
		return "", time.Time{}, invalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", time.Time{}, invalid
	}
	var claims struct {
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	if json.Unmarshal(raw, &claims) != nil || !regexp.MustCompile(`^[A-Za-z0-9_:-]{1,128}$`).MatchString(claims.Sub) || claims.Exp <= time.Now().Unix() {
		return "", time.Time{}, invalid
	}
	return claims.Sub, time.Unix(claims.Exp, 0).UTC(), nil
}

func runDeletionConfirm(c *cobra.Command, _ []string) error {
	email, _ := c.Flags().GetString("confirm-email")
	if !boolFlag(c, "yes") || email == "" {
		return deletionError(2, "CONFIRMATION_REQUIRED", "--yes and --confirm-email are required. "+deletionWarning)
	}
	return continueDeletion(c, "confirm", email)
}
func runDeletionStatus(c *cobra.Command, _ []string) error { return continueDeletion(c, "status", "") }
func runDeletionCancel(c *cobra.Command, _ []string) error { return continueDeletion(c, "cancel", "") }

func continueDeletion(c *cobra.Command, operation, email string) error {
	var id string
	if operation != "start" {
		var err error
		id, err = deletionID(c)
		if err != nil {
			return err
		}
	}
	origin, endpoint, err := deletionSettings(c)
	if err != nil {
		return err
	}
	lock, err := deletionLock()
	if err != nil {
		return err
	}
	defer releaseLoginLock(lock)
	if operation == "start" {
		old, err := deletionState()
		if err != nil {
			return err
		}
		return prepareDeletion(c, old, email, origin, endpoint)
	}
	s, err := loadDeletion(id, origin, endpoint)
	if err != nil {
		return err
	}
	if operation == "cancel" {
		return cancelDeletion(c, s)
	}
	submit := operation == "confirm"
	if submit && email != s.Email {
		return deletionError(2, "EMAIL_MISMATCH", "--confirm-email must exactly match the prepared email address")
	}
	if s.State == "completed" {
		return outputDeletion(deletionResult(s, "local_completed_receipt"))
	}
	if s.Proof == "" {
		if !submit && !boolFlag(c, "code-stdin") {
			e := deletionFailure("VERIFICATION_REQUIRED", "email verification required; deletion has not been confirmed")
			return deletionResultError(e, deletionResult(s, "local_continuation"))
		}
		if err := verifyDeletionProof(c, s); err != nil {
			return err
		}
	}
	if !s.ProofExpiresAt.After(time.Now()) {
		return expiredDeletionProof(s)
	}
	if submit {
		// Record the request ID before DELETE so retries use the original key.
		if s.RequestID == "" {
			s.RequestID = api.GenerateNew()
		}
		s.Submitted, s.State = true, "unknown"
		if err := saveDeletion(s); err != nil {
			return err
		}
	}
	client, err := api.NewAccountDeletionClient(endpoint, s.Proof, Version, resolvedCfg.AllowCustomAPIURL)
	if err != nil {
		return deletionFailure("INVALID_CONFIGURATION", "deletion client is unavailable")
	}
	var r *api.AccountDeletionResponse
	var status int
	if submit {
		r, status, err = client.Delete(c.Context(), s.RequestID, boolFlag(c, "apple-manual-fallback-confirmed"))
	} else {
		r, status, err = client.Status(c.Context())
	}
	return finishDeletion(s, r, status, err)
}

func cancelDeletion(c *cobra.Command, s *config.PendingDeletion) error {
	id := s.ChallengeID
	if s.Submitted || s.State == "completed" {
		return deletionFailure("ALREADY_SUBMITTED", "a submitted deletion cannot be cancelled; check status")
	}
	clerk, err := newEmailClient()
	if err != nil {
		return deletionFailure("AUTH_FAILED", "authentication cleanup unavailable")
	}
	defer clerk.Close()
	if clerk.RestoreNativeClientToken(s.NativeClientToken) != nil || clerk.Cleanup(c.Context()) != nil {
		return deletionFailure("AUTH_CLEANUP_FAILED", "temporary authentication cleanup could not be confirmed; state retained")
	}
	if config.ClearPendingDeletion(id) != nil {
		return deletionFailure("PENDING_STATE_UNAVAILABLE", "could not remove cancelled challenge")
	}
	return outputDeletion(map[string]any{"success": true, "deleted": false, "state": "cancelled", "challenge_id": id})
}

func finishDeletion(s *config.PendingDeletion, r *api.AccountDeletionResponse, httpStatus int, requestErr error) error {
	if r == nil {
		return deletionReceiptError(deletionResult(s, "unverified_response"), "DELETION_OUTCOME_UNKNOWN", "deletion outcome could not be verified; recovery state retained")
	}
	s.State = cmp.Or(r.State, "unknown")
	s.CorrelationID = cmp.Or(r.CorrelationID, s.CorrelationID)
	if s.State == "completed" && r.Success && requestErr == nil {
		s.AppleAuthorization = r.AppleAuthorization
		s.CompletedAt = time.Now().UTC()
		s.Proof, s.NativeClientToken, s.SessionID = "", "", ""
	}
	saveErr := saveDeletion(s)
	if saveErr != nil && s.State != "completed" {
		return saveErr
	}
	result := deletionResult(s, "server_response")
	result["local_receipt_saved"] = saveErr == nil
	result["http_status"] = httpStatus
	result["retryable"] = r.Retryable
	result["partial_cleanup"] = r.PartialCleanup
	if r.ErrorCode != "" {
		result["error_code"] = r.ErrorCode
	}
	if r.ErrorCategory != "" {
		result["error_category"] = r.ErrorCategory
	}
	if r.PendingCount != nil {
		result["pending_count"] = r.PendingCount
	}
	if r.RetryAfterSeconds != nil {
		result["retry_after_seconds"] = r.RetryAfterSeconds
	}
	if saveErr != nil {
		result["warning"] = "Server completion was verified but the local receipt could not be saved; retain this receipt and remove temporary state from the private config directory."
		return deletionReceiptError(result, "LOCAL_RECEIPT_SAVE_FAILED", "server deletion completed but the local receipt could not be saved; retain the receipt and remove temporary authentication state")
	}
	if s.State == "completed" {
		return outputDeletion(result)
	}
	return deletionResultError(deletionFailure("DELETION_INCOMPLETE", "account deletion is incomplete; recovery state retained"), result)
}

func expiredDeletionProof(s *config.PendingDeletion) error {
	return deletionReceiptError(deletionResult(s, "local_continuation"), "PROOF_EXPIRED", "deletion outcome remains unresolved because temporary proof expired; reauthenticate with the same email or contact support with the saved request ID")
}

func deletionReceiptError(result map[string]any, reason, message string) *exitError {
	result["error_code"] = reason
	return deletionResultError(deletionFailure(reason, message), result)
}

func verifyDeletionProof(c *cobra.Command, s *config.PendingDeletion) error {
	if !s.ExpiresAt.After(time.Now()) {
		return deletionFailure("CHALLENGE_EXPIRED", "email challenge expired; run start with the same email")
	}
	if !boolFlag(c, "code-stdin") {
		return deletionError(2, "INVALID_CODE", "--code-stdin is required; verification codes must not be command arguments")
	}
	code, e := stdinCode(c)
	if e != nil {
		return deletionError(2, "INVALID_CODE", "provide exactly six digits through stdin")
	}
	clerk, e := newEmailClient()
	if e != nil {
		return deletionFailure("AUTH_FAILED", "authentication is unavailable")
	}
	preserved := false
	defer releaseEmailClient(clerk, &preserved, false)
	if clerk.RestoreNativeClientToken(s.NativeClientToken) != nil {
		return deletionFailure("PENDING_STATE_INVALID", "authentication continuation is invalid")
	}
	proof, verifyErr := clerk.VerifyEmailCode(c.Context(), clerkfapi.Challenge{SignInID: s.SignInID, EmailAddressID: s.EmailAddressID}, code)
	if rotated, exportErr := clerk.ExportNativeClientToken(); exportErr == nil {
		s.NativeClientToken = rotated
	}
	if verifyErr == nil {
		owner, expiry, err := deletionProofIdentity(proof.Token)
		if err != nil || (s.OwnerID != "" && owner != s.OwnerID) {
			return deletionFailure("OWNER_MISMATCH", "session proof does not match the original deletion account")
		}
		s.OwnerID, s.Proof, s.ProofExpiresAt = owner, proof.Token, expiry
		s.SessionID, s.State = proof.SessionID, "ready"
	}
	if err := saveDeletion(s); err != nil {
		return err
	}
	preserved = true
	if verifyErr != nil {
		return deletionFailure("AUTH_FAILED", "email verification failed; deletion was not submitted")
	}
	return nil
}

func deletionResultError(e *exitError, result map[string]any) *exitError {
	e.jsonPayload = result
	if !flagJSON {
		_ = outputDeletion(result)
	}
	return e
}
