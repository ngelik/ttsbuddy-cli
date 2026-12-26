package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/spf13/cobra"
)

var doctorOnline bool

var doctorCLICredentialPattern = regexp.MustCompile(`^ttsc_[0-9a-f]{8}_[0-9a-f]{48}$`)

const agentAuthURL = "https://www.ttsbuddy.com/auth.md"

type doctorCheck struct {
	Reason  string         `json:"reason,omitempty"`
	Action  *api.CLIAction `json:"action,omitempty"`
	Name    string         `json:"name"`
	Status  string         `json:"status"`
	Message string         `json:"message,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

type doctorReport struct {
	Ready       bool          `json:"ready"`
	Checks      []doctorCheck `json:"checks"`
	NextActions []string      `json:"next_actions,omitempty"`
}

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check local CLI readiness and configuration",
	Long:  "Inspect local configuration and credentials without changing them. Use --online for bounded read-only connectivity checks.",
	Args:  noArgs,
	RunE:  runDoctor,
}

func init() {
	doctorCmd.Flags().BoolVar(&doctorOnline, "online", false, "run bounded read-only connectivity checks")
	rootCmd.AddCommand(doctorCmd)
}

func runDoctor(cmd *cobra.Command, _ []string) error {
	var configPath string
	var cfg *config.Config
	pathErr, loadErr := configDirOverrideErr, configDirOverrideErr
	if pathErr == nil {
		configPath, pathErr = config.ConfigPath()
		cfg, loadErr = config.Load()
	}
	if cfg == nil {
		cfg = &config.Config{}
	}
	directory, next := doctorDirectory(configPath, pathErr)
	file := doctorCheck{Name: "config_file", Status: "healthy"}
	if loadErr != nil {
		file.Status, file.Message = "failed", "config file could not be read or parsed"
		next = append(next, "Repair or remove the malformed config file, then run doctor again.")
	}

	flags := credentialFlags(cmd)
	resolved, warnings := config.Resolve(cfg, flags)
	flagged := flags.APIKey != nil
	credentialStatus := doctorCredentialStatus(cfg, resolved, flagged)
	credential := doctorCheck{Name: "credential", Status: credentialStatus,
		Details: doctorCredentialDetails(cfg, resolved, flagged),
		Message: "credential syntax checked locally; --online verifies CLI sessions and connectivity"}
	if len(warnings) > 0 {
		// Warnings may include secret values.
		credential.Status, credential.Message = "warning", "one or more stored settings were ignored"
	}
	mode := doctorMode(resolved.APIURL)
	if credentialStatus != "healthy" {
		suggestion := authMethodSuggestion
		if flagged {
			suggestion = "Provide a valid permanent key or run either: ttsbuddy auth email or ttsbuddy auth browser"
			if strings.TrimSpace(flagAPIKey) == "ttsb_demo_cli" && mode != "demo" {
				suggestion = "Use ttsb_demo_cli only with the official /v1/cli-demo endpoint, or provide a real permanent key."
			}
		}
		next = append(next, suggestion)
	}
	checks := []doctorCheck{
		{Name: "version", Status: "healthy", Details: map[string]any{"version": Version}},
		directory, file, credential,
	}
	add := func(group []doctorCheck, actions []string) {
		checks = append(checks, group...)
		next = append(next, actions...)
	}
	add(doctorEndpointChecks(resolved))
	checks = append(checks, doctorCheck{Name: "mode", Status: "healthy", Details: map[string]any{"mode": mode}})
	switch {
	case !doctorOnline:
		add(connectivity("not_checked", "offline checks only; rerun with --online for bounded read-only connectivity", nil))
	case doctorHasBlockingCheck(checks):
		add(connectivity("not_checked", "repair the failed local configuration checks before running online diagnostics", nil))
	default:
		add(doctorOnlineChecks(cmd.Context(), cfg, resolved, credential.Details["source"]))
	}
	ready := credentialStatus == "healthy" && !doctorHasBlockingCheck(checks)
	report := doctorReport{ready, checks, uniqueStrings(next)}
	const notReady = "CLI is not ready; see doctor output for next actions"
	if flagJSON {
		if ready {
			return writeCompactJSON(report)
		}
		return &exitError{code: 1, msg: notReady, jsonPayload: report}
	}
	fmt.Printf("TTSBuddy doctor: %s\n", map[bool]string{true: "ready", false: "not ready"}[ready])
	for _, check := range checks {
		if check.Reason == configDirPermissionsReason {
			d := check.Details
			fmt.Printf("FAIL config_directory\nPath: %s\nPermissions: %s\nRequired: %s (owner access only)\n\n%s\n",
				d["path"], d["actual_mode"], d["required_mode"], check.Message)
			continue
		}
		if check.Message != "" {
			check.Status += " — " + check.Message
		}
		fmt.Printf("%-16s %s\n", check.Name, check.Status)
	}
	for _, action := range report.NextActions {
		fmt.Printf("Next: %s\n", action)
	}
	if !ready {
		return plainExit(1, notReady)
	}
	return nil
}

func doctorDirectory(path string, pathErr error) (doctorCheck, []string) {
	check := doctorCheck{Name: "config_directory", Status: "failed"}
	var next []string
	if pathErr != nil {
		check.Message = "could not resolve the config directory"
		check.Details = map[string]any{}
		if strings.TrimSpace(flagConfigDir) != "" {
			check.Details["requested"] = flagConfigDir
		}
		return check, []string{"Set TTSBUDDY_CONFIG_DIR to an accessible absolute directory."}
	}
	dir := filepath.Dir(path)
	check.Details = map[string]any{"path": dir}
	if err := config.CheckConfigDirPermissions(dir); err != nil {
		var perm *config.ConfigDirPermissionsError
		if !errors.As(err, &perm) {
			check.Message = "config directory cannot be used; inspect its type and access permissions"
			return check, nil
		}
		check.Reason = configDirPermissionsReason
		check.Message = "Email authentication requires this directory to have mode 0700 (owner access only)."
		check.Details, check.Action = configPermissionDetails(perm), configPermissionAction(perm)
		return check, []string{"Fix: " + configPermissionFix(perm), "Then rerun: ttsbuddy doctor --json"}
	}
	info, err := os.Lstat(dir)
	switch {
	case os.IsNotExist(err):
		check.Status, check.Message = "warning", "config directory does not exist yet"
	case err != nil:
		check.Details, check.Message = nil, "config directory cannot be inspected"
		next = []string{"Check permissions for the configured CLI directory."}
	case !info.IsDir():
		check.Details, check.Message = nil, "configured path is not a directory"
		next = []string{"Choose an absolute directory for CLI configuration."}
	default:
		check.Status = "healthy"
	}
	return check, next
}

func doctorFlagKind(apiURL string) string {
	flag := strings.TrimSpace(flagAPIKey)
	if flag == "ttsb_demo_cli" && doctorMode(apiURL) == "demo" {
		return "demo"
	}
	return doctorCredentialKind(flag)
}

func doctorCredentialStatus(_ *config.Config, resolved *config.ResolvedConfig, flagSet bool) string {
	if resolved == nil {
		return "warning"
	}
	key := strings.TrimSpace(resolved.APIKey)
	if key == "" {
		return "warning"
	}
	if flagSet {
		switch doctorFlagKind(resolved.APIURL) {
		case "demo":
			return "healthy"
		case "none":
			return "warning"
		}
	}
	if config.IsExternalCredential(key) || doctorCLICredentialPattern.MatchString(key) {
		return "healthy"
	}
	return "warning"
}

func doctorCredentialDetails(cfg *config.Config, resolved *config.ResolvedConfig, flagSet bool) map[string]any {
	source, kind := "none", "none"
	if resolved == nil {
		resolved = &config.ResolvedConfig{}
	}
	key := resolved.APIKey
	if flagSet {
		source, kind = "flag", doctorFlagKind(resolved.APIURL)
		if kind == "none" {
			kind = "permanent"
		}
	} else if env := strings.TrimSpace(os.Getenv("TTSBUDDY_API_KEY")); config.IsExternalCredential(env) {
		source, kind = "environment", doctorCredentialKind(env)
	} else if cfg != nil && key != "" {
		if session, warning := config.ActiveCLISession(cfg, time.Now()); session != nil && warning == "" && session.Credential == key {
			source, kind = "cli_session", "temporary"
		} else if key == cfg.APIKey && config.IsExternalCredential(key) {
			source, kind = "config", doctorCredentialKind(key)
		}
	}
	details := map[string]any{"configured": key != "", "source": source, "kind": kind}
	if cfg != nil && cfg.CLISession != nil {
		if expires, err := time.Parse(time.RFC3339, cfg.CLISession.ExpiresAt); err == nil {
			details["session_expires_at"] = accessTime(expires)
		}
	}
	return details
}

func doctorEndpointChecks(resolved *config.ResolvedConfig) ([]doctorCheck, []string) {
	if resolved == nil {
		return []doctorCheck{{Name: "endpoints", Status: "failed", Message: "configuration could not be resolved"}}, []string{"Check the CLI endpoint configuration."}
	}
	checks := make([]doctorCheck, 0, 3)
	next := make([]string, 0, 2)
	inspect := func(name, raw string, credentialed bool) {
		check := doctorCheck{Name: name, Status: "healthy", Details: map[string]any{"url": doctorSafeURL(raw)}}
		switch {
		case endpointURL(raw) == nil:
			check.Status, check.Message = "failed", "endpoint URL is invalid"
			next = append(next, "Use an HTTPS endpoint or an explicitly allowed local endpoint.")
		case credentialed && config.CheckCredentialedAPIURL(raw, resolved.AllowCustomAPIURL) != nil:
			check.Status, check.Message = "failed", "credentialed endpoint is not trusted"
			next = append(next, "Use the official TTS Buddy endpoint or explicitly enable a trusted custom endpoint.")
		}
		checks = append(checks, check)
	}
	inspect("api_endpoint", resolved.APIURL, true)
	inspect("cli_auth_endpoint", resolved.CLIAuthURL, true)
	inspect("tts_endpoint", resolved.TTSAPIBaseURL, false)
	return checks, next
}

func connectivity(state, message string, details map[string]any, next ...string) ([]doctorCheck, []string) {
	return []doctorCheck{{Name: "connectivity", Status: state, Message: message, Details: details}}, next
}

func doctorOnlineChecks(parent context.Context, cfg *config.Config, resolved *config.ResolvedConfig, credentialSource any) ([]doctorCheck, []string) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	if resolved == nil {
		return connectivity("failed", "configuration could not be resolved", nil, "Repair the local configuration before running online checks.")
	}
	if credentialSource == "flag" && doctorCredentialStatus(cfg, resolved, true) != "healthy" {
		return connectivity("failed", "the credential supplied by --key is invalid", nil, "Provide a valid permanent key or use browser/email authentication.")
	}
	if credentialSource == "cli_session" {
		session, warning := config.ActiveCLISession(cfg, time.Now())
		if session == nil || warning != "" {
			return connectivity("failed", "stored CLI session is not usable", nil, authMethodSuggestion)
		}
		client, err := api.NewCLIAuthClient(resolved.CLIAuthURL, session.Credential, Version, resolved.AllowCustomAPIURL)
		if err != nil {
			return connectivity("failed", "CLI session endpoint is invalid", nil, "Check the CLI authentication endpoint configuration.")
		}
		response, status, err := client.Status(ctx)
		if err != nil {
			mapped := classifyCLIAuthHTTPError(err, authMethodSuggestion)
			return connectivity("failed", mapped.msg, map[string]any{"http_status": status}, mapped.nextAction)
		}
		if !validSessionStatus(response) || !response.Credential.Usable || !response.Entitlement.APIAccess {
			return connectivity("failed", "CLI session is not usable for API access", nil, authMethodSuggestion)
		}
		return connectivity("healthy", "CLI session and API entitlement verified", nil)
	}
	if resolved.APIKey == "" {
		return connectivity("not_checked", "no credential is configured", nil)
	}
	if config.IsAgentCredential(resolved.APIKey) {
		return doctorAgentCredentialChecks(ctx, resolved)
	}
	// Permanent ttsb credentials are never sent to the CLI-auth endpoint. A
	// public voices request verifies network reachability without disclosing it.
	client := api.NewClient("", "", Version)
	if _, err := client.FetchVoices(ctx, resolved.TTSAPIBaseURL); err != nil {
		return connectivity("failed", "public voice endpoint could not be reached", nil, "Check network access and the TTS API endpoint.")
	}
	return connectivity("healthy", "public voice endpoint reachable; permanent key syntax checked locally", nil)
}

func doctorAgentCredentialChecks(ctx context.Context, resolved *config.ResolvedConfig) ([]doctorCheck, []string) {
	client := api.NewClient(resolved.APIURL, resolved.APIKey, Version)
	response, status, err := client.VerifyCredential(ctx)
	details := map[string]any{"http_status": status}
	if status == 400 && response != nil && response.Error != nil && response.Error.Code == api.ErrInvalidRequest && response.Error.Message == "'id' query parameter is required" {
		return connectivity("healthy", "agent access token authenticated and API entitlement verified", details)
	}
	if status == 401 {
		return connectivity("failed", agentRejected, nil, renewAgent)
	}
	if status == 403 {
		return connectivity("failed", "agent access is not entitled for TTS Buddy API access", details, "Check the account plan and API access at "+billingPage)
	}
	if err != nil {
		return connectivity("failed", "agent credential could not be verified", details, "Check network access and the TTS Buddy API endpoint.")
	}
	return connectivity("failed", "agent credential check returned an unexpected response", details, "Retry the agent credential check or renew the agent authorization through Auth.md: "+agentAuthURL)
}

func doctorCredentialKind(credential string) string {
	if config.IsAgentCredential(credential) {
		return "agent_session"
	}
	if config.IsSubscriptionCredential(credential) {
		return "permanent"
	}
	return "none"
}

func endpointURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil
	}
	return u
}

func doctorMode(apiURL string) string {
	u := endpointURL(apiURL)
	if u == nil || u.Scheme != "https" || u.Port() != "" {
		return "real"
	}
	host := strings.ToLower(u.Hostname())
	if (host == "www.ttsbuddy.com" || host == "ttsbuddy.com") && strings.TrimRight(u.Path, "/") == "/v1/cli-demo" {
		return "demo"
	}
	return "real"
}

func doctorSafeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "configured"
	}
	safe := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}
	return safe.String()
}

func doctorHasBlockingCheck(checks []doctorCheck) bool {
	return slices.ContainsFunc(checks, func(c doctorCheck) bool { return c.Status == "failed" })
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}
