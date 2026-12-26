package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/clerkfapi"
	"github.com/ngelik/ttsbuddy-cli/internal/clerkoauth"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/prompt"
	"github.com/spf13/cobra"
)

var (
	authLocalOnly, authEmailStartSignup, authEmailVerifyStdin   bool
	authEmailStartAddress, authEmailVerifyID, authEmailCancelID string
)

const codeStdinHelp = "read the six-digit verification code from stdin"
const signupEmailAddressBlockedMessage = "This email address is not allowed for signup. Use a different, non-disposable email address and run: ttsbuddy auth email --signup"

var ClerkOAuthClientID = "gRApqxGCscvVfceh"

var ClerkOAuthIssuer = config.DefaultClerkFAPIURL

var runBrowserOAuth = func(ctx context.Context, issuer, clientID string, allowCustom bool, output io.Writer) (string, error) {
	client, err := clerkoauth.New(clerkoauth.Config{IssuerURL: issuer, ClientID: clientID, AllowCustomIssuer: allowCustom, Output: output})
	if err != nil {
		return "", err
	}
	return client.Run(ctx)
}

func accessGroup(name, help string) *cobra.Command {
	return newCommand(name, help, noArgs, func(c *cobra.Command, _ []string) error { return c.Help() })
}

var authCmd = accessGroup("auth", "Sign in and manage the CLI session")

const loginHelp = "Sign in with an email code (or create an account with --signup)"

var authLoginCmd = newCommand("login", loginHelp, noArgs, runAuthLogin)
var authEmailCmd = newCommand("email", loginHelp, noArgs, runAuthLogin)
var authEmailStartCmd = newCommand("start", "Start a machine-readable email authentication challenge", noArgs, runAuthEmailStart)
var authEmailVerifyCmd = newCommand("verify", "Verify a prepared email authentication challenge", rejectPositionalAuthCode, runAuthEmailVerify)
var authEmailCancelCmd = newCommand("cancel", "Cancel a prepared email authentication challenge", noArgs, runAuthEmailCancel)
var authBrowserCmd = newCommand("browser", "Sign in with a browser", noArgs, runAuthBrowser)
var authStatusCmd = newCommand("status", "Show CLI session status", noArgs, runAuthStatus)
var authLogoutCmd = newCommand("logout", "Sign out the CLI session", noArgs, runAuthLogout)

func init() {
	authLogoutCmd.Flags().BoolVar(&authLocalOnly, "local-only", false, "remove local session without server revocation")
	const signupHelp = "create a new account instead of signing in"
	for _, c := range []*cobra.Command{authLoginCmd, authEmailCmd} {
		c.Flags().Bool("signup", false, signupHelp)
	}
	authEmailStartCmd.Flags().StringVar(&authEmailStartAddress, "email", "", "email address to use for the challenge")
	authEmailStartCmd.Flags().BoolVar(&authEmailStartSignup, "signup", false, signupHelp)
	const idHelp = "opaque challenge ID returned by auth email start"
	authEmailVerifyCmd.Flags().StringVar(&authEmailVerifyID, "challenge-id", "", idHelp)
	authEmailVerifyCmd.Flags().BoolVar(&authEmailVerifyStdin, "code-stdin", false, codeStdinHelp)
	authEmailCancelCmd.Flags().StringVar(&authEmailCancelID, "challenge-id", "", idHelp)
	authEmailCmd.AddCommand(authEmailStartCmd, authEmailVerifyCmd, authEmailCancelCmd)
	authCmd.AddCommand(authLoginCmd, authEmailCmd, authBrowserCmd, authStatusCmd, authLogoutCmd)
	rootCmd.AddCommand(authCmd)
}

func rejectAuthGlobalCredentialFlags(cmd *cobra.Command, login bool) error {
	if cmd.Flags().Changed("key") {
		return plainExit(2, "--key is not supported by auth commands")
	}
	if login && flagJSON {
		return plainExit(2, "--json is not supported by auth login")
	}
	return nil
}

func rejectPositionalAuthCode(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return cliError(2, "verification codes cannot be command-line arguments; use --code-stdin for automation or the interactive prompt", "INVALID_ARGUMENT", "Provide the six-digit code through --code-stdin.", false)
	}
	return nil
}

func validateAuthURL(resolved *config.ResolvedConfig) error {
	if resolved == nil {
		return errors.New("config not loaded")
	}
	return config.CheckCredentialedAPIURL(resolved.CLIAuthURL, resolved.AllowCustomAPIURL)
}

func checkClerkEndpoint() error {
	return config.CheckCredentialedAPIURL(resolvedCfg.ClerkFrontendAPIURL, resolvedCfg.AllowCustomAPIURL)
}

func newEmailClient() (*clerkfapi.Client, error) {
	return clerkfapi.New(resolvedCfg.ClerkFrontendAPIURL, Version)
}

// Preserve Clerk state for retries and completed exchanges. Otherwise revoke it even on caller cancellation.
func releaseEmailClient(client *clerkfapi.Client, keep *bool, warn bool) {
	if !shouldAttemptClerkCleanup(*keep) {
		client.Close()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if client.Cleanup(ctx) != nil && warn {
		fmt.Fprintln(os.Stderr, "Warning: temporary authentication cleanup could not be confirmed.")
	}
}

func startEmail(ctx context.Context, client *clerkfapi.Client, signup bool, email string) (*config.PendingAuth, error) {
	if signup {
		ch, err := client.StartEmailSignUp(ctx, email)
		if err != nil {
			return nil, classifyClerkAuthError(err, true)
		}
		return &config.PendingAuth{Mode: "signup", SignUpID: ch.SignUpID}, nil
	}
	ch, err := client.StartEmailCode(ctx, email)
	if err != nil {
		return nil, classifyClerkAuthError(err, false)
	}
	return &config.PendingAuth{Mode: "login", SignInID: ch.SignInID, EmailAddressID: ch.EmailAddressID}, nil
}
func verifyEmail(ctx context.Context, client *clerkfapi.Client, s *config.PendingAuth, code string) (*clerkfapi.SessionProof, error) {
	if s.Mode == "signup" {
		return client.VerifyEmailSignUp(ctx, clerkfapi.SignUpChallenge{SignUpID: s.SignUpID}, code)
	}
	return client.VerifyEmailCode(ctx, clerkfapi.Challenge{SignInID: s.SignInID, EmailAddressID: s.EmailAddressID}, code)
}
func runAuthLogin(cmd *cobra.Command, _ []string) error   { return interactiveLogin(cmd, false) }
func runAuthBrowser(cmd *cobra.Command, _ []string) error { return interactiveLogin(cmd, true) }

func releaseLoginLock(lock *config.LoginLock) { _ = lock.Release() }

func interactiveLogin(cmd *cobra.Command, browser bool) error {
	if err := rejectAuthGlobalCredentialFlags(cmd, true); err != nil {
		return err
	}
	if err := validateAuthURL(resolvedCfg); err != nil {
		return err
	}
	issuer, clientID := ClerkOAuthIssuer, ClerkOAuthClientID
	if browser {
		if resolvedCfg.AllowCustomAPIURL {
			issuer = cmp.Or(os.Getenv("TTSBUDDY_CLERK_OAUTH_ISSUER"), issuer)
			clientID = cmp.Or(os.Getenv("TTSBUDDY_CLERK_OAUTH_CLIENT_ID"), clientID)
		}
		if clientID == "" {
			return plainExit(1, "browser authentication is not configured: missing Clerk OAuth client ID")
		}
	} else if err := checkClerkEndpoint(); err != nil {
		return err
	}
	lock, err := config.AcquireLoginLock()
	if err != nil {
		return plainExit(1, err.Error())
	}
	defer releaseLoginLock(lock)
	fmt.Fprintln(os.Stderr, "Signing in successfully will sign out any existing CLI session on another machine.")
	ctx := cmd.Context()
	if browser {
		token, err := runBrowserOAuth(ctx, issuer, clientID, resolvedCfg.AllowCustomAPIURL, cmd.ErrOrStderr())
		if err != nil {
			return plainExit(1, err.Error())
		}
		_, err = exchangeAndStoreCLISession(ctx, token, true)
		return err
	}
	signup := boolFlag(cmd, "signup")
	if signup {
		fmt.Fprintln(os.Stderr, "Creating a TTS Buddy account using email verification.")
	}
	p := prompt.New(cmd.InOrStdin(), cmd.ErrOrStderr())
	email, err := p.RequiredLine("Email: ", 254)
	if err != nil {
		return plainExit(2, err.Error())
	}
	client, err := newEmailClient()
	if err != nil {
		return err
	}
	keep := false
	defer releaseEmailClient(client, &keep, true)
	state, err := startEmail(ctx, client, signup, email)
	if err != nil {
		return err
	}
	if signup {
		fmt.Fprintln(os.Stderr, "If this is a new eligible address, check your email for a verification code.")
		fmt.Fprintln(os.Stderr, "Already registered? "+authMethodSuggestion)
	} else {
		fmt.Fprintln(os.Stderr, "If this address belongs to an eligible TTS Buddy account, check your email for a code.")
	}
	code, err := checkedCode(p.Secret("Code: ", 6))
	if err != nil {
		return plainExit(2, err.Error())
	}
	proof, err := verifyEmail(ctx, client, state, code)
	if err != nil {
		return classifyClerkAuthError(err, signup)
	}
	keep, err = exchangeAndStoreCLISession(ctx, proof.Token, false)
	return err
}

const pendingAuthHandoff = "Successful sign-in replaces any existing CLI session. A human/mailbox owner must authorize this sign-in and provide the six-digit code, or use explicitly authorized mailbox access."

func authOrigin(raw string) (string, error) {
	u := endpointURL(strings.TrimSpace(raw))
	if u == nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("authentication origin is invalid")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func validateStructuredAuthConfig() (clerkOrigin, apiOrigin string, err error) {
	if err := validateAuthURL(resolvedCfg); err != nil {
		return "", "", err
	}
	if _, err := authClient(""); err != nil {
		return "", "", err
	}
	if err := checkClerkEndpoint(); err != nil {
		return "", "", err
	}
	clerkOrigin, err = authOrigin(resolvedCfg.ClerkFrontendAPIURL)
	if err != nil {
		return "", "", err
	}
	apiOrigin, err = authOrigin(resolvedCfg.CLIAuthURL)
	if err != nil {
		return "", "", err
	}
	return clerkOrigin, apiOrigin, nil
}

func authClient(token string) (*api.CLIAuthClient, error) {
	return api.NewCLIAuthClient(resolvedCfg.CLIAuthURL, token, Version, resolvedCfg.AllowCustomAPIURL)
}

func accessTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

const startEmailCommand = "ttsbuddy auth email start --email <address>"
const signInCommand = startEmailCommand + " --json"
const signUpCommand = startEmailCommand + " --signup --json"

func emailStartCommand(signup bool) string {
	if signup {
		return signUpCommand
	}
	return signInCommand
}
func verifyCommand(id string) string {
	return "ttsbuddy auth email verify --challenge-id " + id + " --code-stdin --json"
}

func pendingChallengeResult(state *config.PendingAuth) map[string]any {
	id, expires := state.ChallengeID, accessTime(state.ExpiresAt)
	const scope = "cli_continuation_deadline"
	return map[string]any{
		"success":                     true,
		"status":                      "verification_required",
		"challenge_id":                id,
		"mode":                        state.Mode,
		"requires_email_verification": true,
		"human_action_required":       false,
		"next_action":                 "Provide the six-digit code from the authorized mailbox via: " + verifyCommand(id),
		"expires_at":                  expires,
		"expiry_scope":                scope,
		"handoff":                     pendingAuthHandoff,
		"next_step": map[string]any{
			"status":       "awaiting_verification_code",
			"challenge_id": id,
			"expires_at":   expires,
			"expiry_scope": scope,
			"required_input": map[string]string{
				"name": "verification_code", "channel": "stdin",
			},
			"action": verifyCodeAction(id),
			"if_mailbox_unavailable": map[string]string{
				"action":  "ask_user_for_verification_code",
				"message": "Ask the authorized mailbox owner for the six-digit verification code and wait for their reply. Keep the same challenge ID and config directory to resume. Do not put the code in command arguments or logs.",
			},
		},
	}
}

func renderPendingChallenge(state *config.PendingAuth) error {
	if flagJSON {
		return writeCompactJSON(pendingChallengeResult(state))
	}
	fmt.Fprintf(os.Stderr, `Email authentication challenge prepared.
%s
The CLI continuation expires at %s (this is not a claimed provider OTP lifetime).
Continue with: ttsbuddy auth email verify --challenge-id %s
`, pendingAuthHandoff, accessTime(state.ExpiresAt), state.ChallengeID)
	return nil
}

var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

func checkedCode(value string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if !sixDigits.MatchString(value) {
		return "", errors.New("code must be exactly six digits")
	}
	return value, nil
}
func stdinCode(c *cobra.Command) (string, error) {
	data, err := io.ReadAll(io.LimitReader(c.InOrStdin(), 9))
	if err != nil {
		return "", errors.New("unable to read verification code")
	}
	if len(data) > 8 {
		return "", errors.New("code input is too long")
	}
	return checkedCode(strings.TrimSpace(string(data)), nil)
}
func readVerificationCode(cmd *cobra.Command) (string, error) {
	if authEmailVerifyStdin {
		return stdinCode(cmd)
	}
	if flagJSON {
		return "", errors.New("--code-stdin is required with --json")
	}
	return checkedCode(prompt.New(cmd.InOrStdin(), cmd.ErrOrStderr()).Secret("Code: ", 6))
}
func runAuthEmailStart(cmd *cobra.Command, _ []string) error { return emailChallenge(cmd, "start", "") }
func runAuthEmailVerify(cmd *cobra.Command, _ []string) error {
	return emailChallenge(cmd, "verify", authEmailVerifyID)
}
func runAuthEmailCancel(cmd *cobra.Command, _ []string) error {
	return emailChallenge(cmd, "cancel", authEmailCancelID)
}

const startAgain = "Start a new challenge with auth email start."
const useChallengeID = "Use the challenge ID returned by auth email start."

func emailChallenge(cmd *cobra.Command, op, id string) error {
	if err := rejectAuthGlobalCredentialFlags(cmd, false); err != nil {
		return err
	}
	if op == "start" {
		if strings.TrimSpace(authEmailStartAddress) == "" {
			return cliError(2, "--email is required", "INVALID_ARGUMENT", signInCommand, false)
		}
	} else if !config.IsPendingAuthID(id) {
		next := startAgain
		if op == "cancel" {
			next = useChallengeID
		}
		return cliError(2, "--challenge-id must be the opaque ID returned by auth email start", "INVALID_ARGUMENT", next, false)
	}
	if err := checkEmailConfigDirectory(); err != nil {
		return err
	}
	// Validate before locking for start, under the lock for verify. Cancel must work offline.
	var clerkOrigin, apiOrigin string
	validate := func() error {
		var err error
		clerkOrigin, apiOrigin, err = validateStructuredAuthConfig()
		if err != nil {
			return cliError(1, "authentication configuration is invalid", "INVALID_CONFIGURATION", "Check the CLI endpoint configuration.", false)
		}
		return nil
	}
	if op == "start" {
		if err := validate(); err != nil {
			return err
		}
	}
	lock, err := config.AcquireLoginLock()
	if err != nil {
		return cliError(1, err.Error(), "AUTH_IN_PROGRESS", "Wait for the other authentication process to finish.", true)
	}
	defer releaseLoginLock(lock)
	if op == "verify" {
		if err := validate(); err != nil {
			return err
		}
	}
	state, err := config.LoadPendingAuth()
	if err != nil {
		next := "Remove the malformed state only after inspecting the isolated config directory."
		if op != "cancel" {
			if mapped := configPermissionExit(err); mapped != nil {
				return mapped
			}
			next = "Inspect the isolated config directory and run ttsbuddy doctor --json before starting again."
		}
		return cliError(1, "pending authentication state could not be read", "PENDING_STATE_INVALID", next, false)
	}
	verify := op == "verify"
	switch {
	case op == "cancel":
		return cancelEmail(cmd, state, id)
	case verify && state == nil:
		return cliError(1, "no pending authentication challenge", "NO_PENDING_CHALLENGE", "Start one with: "+signInCommand, false)
	case verify && state.ChallengeID != id:
		return cliError(1, "challenge ID does not match the pending authentication", "CHALLENGE_MISMATCH", useChallengeID, false)
	case state == nil || !verify && !state.ExpiresAt.After(time.Now()):
		if state != nil {
			_ = config.ClearPendingAuth(state.ChallengeID)
		}
		return prepareChallenge(cmd, clerkOrigin, apiOrigin)
	case state.ClerkOrigin != clerkOrigin || state.APIOrigin != apiOrigin:
		message := "a pending challenge belongs to a different authentication origin"
		if verify {
			message = "authentication endpoint configuration changed since the challenge started"
		}
		return cliError(1, message, "AUTH_ORIGIN_MISMATCH", "Restore the original endpoint configuration or cancel the pending challenge.", false)
	case verify:
		return verifyChallenge(cmd, state)
	}
	return renderPendingChallenge(state)
}

func prepareChallenge(cmd *cobra.Command, clerkOrigin, apiOrigin string) error {
	client, err := newEmailClient()
	if err != nil {
		return emailUnavailable()
	}
	keep := false
	defer releaseEmailClient(client, &keep, false)
	state, err := startEmail(cmd.Context(), client, authEmailStartSignup, authEmailStartAddress)
	if err != nil {
		return err
	}
	state.ChallengeID, err = config.NewPendingAuthID()
	if err != nil {
		return structuredExitError(1, "could not prepare authentication challenge", "AUTH_ERROR", "AUTH_FAILED", authMethodSuggestion, true, 0)
	}
	state.NativeClientToken, err = client.ExportNativeClientToken()
	state.Version = config.PendingAuthVersion
	state.ClerkOrigin, state.APIOrigin = clerkOrigin, apiOrigin
	state.CreatedAt = time.Now().UTC()
	state.ExpiresAt = state.CreatedAt.Add(config.PendingAuthTTL)
	if err != nil || config.SavePendingAuth(*state) != nil {
		return emailFailure("could not save authentication continuation", "AUTH_STATE_UNAVAILABLE", "Run the browser authentication flow instead.")
	}
	keep = true
	return renderPendingChallenge(state)
}

func emailFailure(message, reason, next string) *exitError {
	return structuredExitError(1, message, "AUTH_ERROR", reason, next, false, 0)
}
func emailUnavailable() error {
	return emailFailure("email authentication is unavailable", "INVALID_CONFIGURATION", "Check the Clerk endpoint configuration.")
}

func verifyChallenge(cmd *cobra.Command, state *config.PendingAuth) error {
	if !state.ExpiresAt.After(time.Now().UTC()) {
		_ = config.ClearPendingAuth(state.ChallengeID)
		next := emailStartCommand(state.Mode == "signup")
		expired := emailFailure("the CLI authentication continuation expired", "CHALLENGE_EXPIRED", next)
		expired.action = requiredAction(actionAuthenticate, "email")
		return expired
	}
	code, err := readVerificationCode(cmd)
	if err != nil {
		invalid := structuredExitError(2, err.Error(), "AUTH_ERROR", "INVALID_CODE", "Provide a bounded six-digit code through stdin for the same challenge: "+verifyCommand(state.ChallengeID), true, 0)
		invalid.action = verifyCodeAction(state.ChallengeID)
		return invalid
	}
	clerk, err := newEmailClient()
	if err != nil {
		return emailUnavailable()
	}
	keep := false
	defer releaseEmailClient(clerk, &keep, false)
	if err := clerk.RestoreNativeClientToken(state.NativeClientToken); err != nil {
		return cliError(1, "pending authentication state is invalid", "PENDING_STATE_INVALID", "Cancel the pending challenge and start again.", false)
	}
	proof, err := verifyEmail(cmd.Context(), clerk, state, code)
	if err != nil {
		if rotated, exportErr := clerk.ExportNativeClientToken(); exportErr == nil && rotated != state.NativeClientToken {
			state.NativeClientToken = rotated
			if saveErr := config.SavePendingAuth(*state); saveErr != nil {
				_ = config.ClearPendingAuth(state.ChallengeID)
				return emailFailure("authentication continuation could not be updated safely", "PENDING_STATE_UNAVAILABLE", startAgain)
			}
		}
		mapped := classifyClerkAuthError(err, state.Mode == "signup")
		if mapped.reason == "INVALID_CODE" {
			mapped.nextAction = "Retry the same challenge: " + verifyCommand(state.ChallengeID)
			mapped.action = verifyCodeAction(state.ChallengeID)
		}
		keep = mapped.retryable
		if !keep {
			_ = config.ClearPendingAuth(state.ChallengeID)
		}
		return mapped
	}
	if err := config.ClearPendingAuth(state.ChallengeID); err != nil {
		return emailFailure("email verification succeeded but the local continuation could not be cleared; no CLI session was stored", "PENDING_STATE_CLEANUP_FAILED", "Remove the pending state only after cleanup is confirmed, then start again.")
	}
	keep, err = exchangeAndStoreCLISession(cmd.Context(), proof.Token, false)
	if err == nil && flagJSON {
		return writeCompactJSON(map[string]any{"success": true, "status": "signed_in", "mode": state.Mode})
	}
	return err
}

// Only confirmed cleanup counts for cancellation. Expired deletion challenges
// permit an unavailable client or unusable token, but never a failed revocation.
func cleanupChallenge(ctx context.Context, token string) (restored, revoked bool) {
	client, err := newEmailClient()
	if err != nil {
		return false, false
	}
	defer client.Close()
	if client.RestoreNativeClientToken(token) != nil {
		return false, false
	}
	return true, client.Cleanup(ctx) == nil
}
func cancelEmail(cmd *cobra.Command, state *config.PendingAuth, id string) error {
	if state == nil || state.ChallengeID != id {
		return cliError(1, "pending authentication challenge was not found", "NO_PENDING_CHALLENGE", startAgain, false)
	}
	if err := config.ClearPendingAuth(state.ChallengeID); err != nil {
		return cliError(1, "pending authentication could not be canceled safely", "PENDING_STATE_CLEANUP_FAILED", "Retry cancel with the same challenge ID after checking the config directory.", true)
	}
	cleanupConfirmed := false
	clerkOrigin, _, originErr := validateStructuredAuthConfig()
	if originErr == nil && clerkOrigin == state.ClerkOrigin {
		ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
		_, cleanupConfirmed = cleanupChallenge(ctx, state.NativeClientToken)
		cancel()
	}
	if flagJSON {
		return writeCompactJSON(map[string]any{"success": true, "status": "canceled", "remote_cleanup_confirmed": cleanupConfirmed})
	}
	_, _ = fmt.Fprintln(os.Stdout, "Pending email authentication canceled.")
	if !cleanupConfirmed {
		fmt.Fprintln(os.Stderr, "Warning: remote Clerk cleanup could not be confirmed; the short-lived challenge will expire.")
	}
	return nil
}

func exchangeAndStoreCLISession(ctx context.Context, proof string, browser bool) (bool, error) {
	client, err := authClient(proof)
	if err != nil {
		return false, err
	}
	exchange := client.Exchange
	if browser {
		exchange = client.ExchangeBrowser
	}
	response, status, err := exchange(ctx)
	if err != nil {
		return false, sessionHTTPError("login exchange", status, err)
	}
	credential, err := validateLoginCredential(response)
	if err != nil {
		return true, err
	}
	_, session, err := storedSession()
	if err != nil {
		return true, err
	}
	expected := ""
	if session != nil {
		expected = session.Credential
	}
	if err := config.StoreCLISession(expected, config.StoredCLISession{Credential: credential.Token, ExpiresAt: credential.ExpiresAt}); err != nil {
		cleanup, cleanupErr := authClient(credential.Token)
		if cleanupErr == nil {
			_, _, cleanupErr = cleanup.Revoke(ctx)
		}
		if cleanupErr != nil {
			return true, plainExit(1, "saving CLI session failed; server cleanup could not be confirmed")
		}
		return true, plainExit(1, "saving CLI session failed; issued session was revoked")
	}
	if !flagJSON {
		if response.Replaced {
			fmt.Fprintln(os.Stderr, "Previous CLI session signed out.")
		}
		fmt.Fprintf(os.Stderr, "Signed in. CLI session expires at %s.\n", credential.ExpiresAt)
	}
	return true, nil
}

func shouldAttemptClerkCleanup(exchangeSucceeded bool) bool {
	return !exchangeSucceeded
}

func validateLoginCredential(response *api.CLIAuthResponse) (*api.CLIAuthCredential, error) {
	if response != nil && response.Success && response.Credential != nil {
		c := response.Credential
		expires, err := time.Parse(time.RFC3339, c.ExpiresAt)
		if c.Type == "cli_session" && c.Scope == "agent_tts" && err == nil && expires.After(time.Now()) &&
			doctorCLICredentialPattern.MatchString(c.Token) {
			return c, nil
		}
	}
	return nil, sessionFailure("INVALID_CREDENTIAL", "CLI login returned an invalid credential")
}
func storedSession() (*config.Config, *config.StoredCLISession, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	return cfg, cfg.CLISession, nil
}

func runAuthStatus(c *cobra.Command, _ []string) error { return manageSession(c, false) }
func runAuthLogout(c *cobra.Command, _ []string) error { return manageSession(c, true) }
func sessionFailure(reason, msg string) *exitError {
	return structuredExitError(1, msg, "CLI_AUTH_ERROR", reason, authMethodSuggestion, false, 0)
}
func sessionHTTPError(action string, status int, err error) *exitError {
	e := classifyCLIAuthHTTPError(err, authMethodSuggestion)
	if status != 0 {
		e.msg = fmt.Sprintf("CLI %s failed (status %d). %s", action, status, e.msg)
	}
	return e
}
func validSessionStatus(response *api.CLIAuthResponse) bool {
	return response != nil && response.Success && response.Credential != nil && response.Entitlement != nil
}
func manageSession(cmd *cobra.Command, logout bool) error {
	if err := rejectAuthGlobalCredentialFlags(cmd, false); err != nil {
		return err
	}
	_, session, err := storedSession()
	if err != nil {
		if logout {
			return err
		}
		return structuredExitError(1, "could not read the CLI session", "CLI_AUTH_ERROR", "LOCAL_STATE_ERROR", "Run ttsbuddy doctor.", false, 0)
	}
	if session == nil {
		if logout {
			return printAuthLogoutResult("signed_out", true)
		}
		return sessionFailure("AUTH_REQUIRED", "Not signed in. "+authMethodSuggestion)
	}
	token := session.Credential
	if logout && authLocalOnly {
		if err := config.ClearCLISession(token); err != nil {
			return err
		}
		if flagJSON {
			return writeCompactJSON(map[string]any{"success": true, "status": "local_only", "remote_revocation_confirmed": false})
		}
		fmt.Fprintln(os.Stderr, "Warning: server validity may continue until the CLI session expires.")
		return nil
	}
	if err := validateAuthURL(resolvedCfg); err != nil {
		return err
	}
	client, err := authClient(token)
	if err != nil {
		return err
	}
	if logout {
		return revokeSession(cmd.Context(), client, token)
	}
	response, status, err := client.Status(cmd.Context())
	if err != nil {
		if status == http.StatusUnauthorized {
			return sessionFailure("SESSION_REJECTED", "CLI session is no longer valid. "+authMethodSuggestion)
		}
		return sessionHTTPError("session status", status, err)
	}
	if !validSessionStatus(response) {
		return sessionFailure("INVALID_RESPONSE", "CLI session status returned an invalid response")
	}
	response.Credential.Token = ""
	if flagJSON {
		return writeCompactJSON(response)
	}
	c, e := response.Credential, response.Entitlement
	_, _ = fmt.Fprintf(os.Stdout, "Credential: %s\nUsable: %t\nExpires: %s\nEntitlement: %s\nAPI access: %t\n",
		c.Status, c.Usable, c.ExpiresAt, e.Status, e.APIAccess)
	return nil
}

func revokeSession(ctx context.Context, client *api.CLIAuthClient, token string) error {
	response, status, revokeErr := client.Revoke(ctx)
	valid := response != nil && response.Success && (response.Status == "revoked" || response.Status == "already_unusable")
	if status != http.StatusUnauthorized && (revokeErr != nil || !valid) {
		payload := map[string]any{"success": false, "error": map[string]any{"code": "CLI_LOGOUT_FAILED", "message": "Logout failed; the local session was retained."}, "local_session_retained": true}
		var httpErr *api.CLIAuthHTTPError
		if errors.As(revokeErr, &httpErr) && httpErr.RetryAfterSeconds > 0 {
			payload["retry_after_seconds"] = httpErr.RetryAfterSeconds
		}
		return &exitError{code: 1, msg: "logout failed; local CLI session retained", jsonPayload: payload}
	}
	if err := config.ClearCLISession(token); err != nil {
		return err
	}
	outcome := "already_unusable"
	if response != nil {
		outcome = cmp.Or(response.Status, outcome)
	}
	return printAuthLogoutResult(outcome, true)
}

func printAuthLogoutResult(status string, success bool) error {
	if flagJSON {
		return writeCompactJSON(map[string]any{"success": success, "status": status})
	}
	if status == "signed_out" {
		_, _ = fmt.Fprintln(os.Stdout, "Already signed out.")
	} else {
		_, _ = fmt.Fprintln(os.Stdout, "Signed out.")
	}
	return nil
}
