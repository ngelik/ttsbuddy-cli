package cmd

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// Only emit known recovery actions.
const (
	actionAuthenticate    = "authenticate"
	actionBrowser         = "browser_authentication"
	actionVerifyCode      = "verify_code"
	actionRetrySubmission = "retry_submission"
	actionStatus          = "status"
	actionDownload        = "download"
	actionAccount         = "account"
	actionInputCorrection = "input_correction"
	actionBillingStatus   = "billing_status"
	actionBillingOwner    = "owner_billing_authorization"
)

func commandAction(actionType string, argv ...string) *api.CLIAction {
	return &api.CLIAction{Type: actionType, Argv: withExecutionContext(argv...)}
}

func withExecutionContext(argv ...string) []string {
	result := append([]string(nil), argv...)
	if configDir := cmp.Or(flagConfigDir, os.Getenv(config.ConfigDirEnv)); configDir != "" {
		result = append(result, "--config-dir", configDir)
	}
	return result
}

func requiredAction(actionType string, inputs ...string) *api.CLIAction {
	return &api.CLIAction{Type: actionType, RequiredInputs: append([]string(nil), inputs...)}
}

func statusAction(jobID string) *api.CLIAction {
	return jobAction(actionStatus, jobID, "")
}

func downloadAction(jobID, outputPath string) *api.CLIAction {
	return jobAction(actionDownload, jobID, outputPath)
}

func jobAction(kind, id, output string) *api.CLIAction {
	if validateJobID(id) != nil {
		return requiredAction(kind, "job_id")
	}
	if output != "" && output != "-" {
		if abs, err := filepath.Abs(output); err == nil {
			output = abs
		}
	}
	// Binary output owns stdout.
	return recoveryCommand(kind, "--output", output, flagJSON && output != "-", "ttsbuddy", kind, id)
}

func recoveryCommand(kind, option, value string, json bool, argv ...string) *api.CLIAction {
	if value != "" {
		argv = append(argv, option, value)
	}
	if json {
		argv = append(argv, "--json")
	}
	return commandAction(kind, argv...)
}

func interruptedDownloadAction(jobID, outputPath string) *api.CLIAction {
	return downloadAction(jobID, outputPath)
}

func submissionRetryAction() *api.CLIAction {
	return requiredAction(actionRetrySubmission, "original_input")
}

func browserAuthAction() *api.CLIAction {
	return commandAction(actionBrowser, "ttsbuddy", "auth", "browser")
}

func authenticateAction() *api.CLIAction {
	return requiredAction(actionAuthenticate, "authentication_method")
}

func verifyCodeAction(challengeID string) *api.CLIAction {
	if challengeID == "" {
		return requiredAction(actionVerifyCode, "challenge_id", "verification_code")
	}
	action := commandAction(actionVerifyCode, "ttsbuddy", "auth", "email", "verify", "--challenge-id", challengeID, "--code-stdin", "--json")
	action.RequiredInputs = []string{"verification_code"}
	return action
}

func accountAction(url string) *api.CLIAction {
	if url == "" {
		return requiredAction(actionAccount, "account_action")
	}
	return &api.CLIAction{Type: actionAccount, URL: url}
}

func inputCorrectionAction() *api.CLIAction {
	return requiredAction(actionInputCorrection, "corrected_input")
}

func billingStatusAction(operationID string) *api.CLIAction {
	return recoveryCommand(actionBillingStatus, "--operation", operationID, flagJSON, "ttsbuddy", "billing", "status")
}

func billingActionFromAPI(action *api.BillingAction, reasons ...string) *api.CLIAction {
	base := ""
	if resolvedCfg != nil {
		base = resolvedCfg.APIURL
	}
	safe := api.SanitizeBillingAction(action, base, reasons...)
	if safe == nil {
		return nil
	}
	if safe.URL != "" {
		return &api.CLIAction{Type: safe.Type, URL: safe.URL}
	}
	return billingStatusAction(safe.Argv[4])
}

func validateJobID(jobID string) error {
	if strings.TrimSpace(jobID) == "" {
		return fmt.Errorf("job ID must not be empty")
	}
	if strings.HasPrefix(jobID, "-") {
		return fmt.Errorf("job ID must not start with '-' (use an opaque job ID returned by TTS Buddy)")
	}
	return nil
}
