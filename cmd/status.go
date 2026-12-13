package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/spf13/cobra"
)

var (
	statusWatch   bool
	statusTimeout string
)

var statusCmd = &cobra.Command{
	Use:   "status [job_id]",
	Short: "Check job status (read-only)",
	Long: `Check the status of a TTS job. Does not download audio.

If no job_id is provided, checks the most recent job.
Use --watch to poll until the job reaches a terminal state.`,
	Args: maxArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runStatus(cmd, args)
	},
}

func init() {
	statusCmd.Flags().BoolVar(&statusWatch, "watch", false, "poll until terminal state or timeout")
	statusCmd.Flags().StringVar(&statusTimeout, "timeout", "", "poll timeout for --watch (default: 10m)")
	rootCmd.AddCommand(statusCmd)
}

func runStatus(cmd *cobra.Command, args []string) error {
	resolved := resolvedCfg
	if resolved == nil {
		return structuredExitError(1, "config not loaded", "CLI_ERROR", "INVALID_CONFIGURATION", "Run ttsbuddy doctor.", false, 0)
	}
	if resolved.APIKey == "" {
		if resolved.CLISessionExpired {
			return structuredExitError(1, "CLI session has expired. "+authMethodSuggestion, "CLI_ERROR", "SESSION_EXPIRED", authMethodSuggestion, false, 0)
		}
		return structuredExitError(2, missingAPIKeyMessage, "CLI_ERROR", "AUTH_REQUIRED", authMethodSuggestion, false, 0)
	}

	// Determine job ID
	var jobID string
	if len(args) > 0 {
		jobID = args[0]
	} else {
		lj, ljErr := config.LoadLastJob()
		if ljErr != nil {
			return structuredExitError(1, "could not read the last job", "CLI_ERROR", "LOCAL_STATE_ERROR", "Pass an explicit job ID: ttsbuddy status <job_id>.", false, 0)
		}
		if lj == nil {
			missing := structuredExitError(2, "no job ID provided and no recent job found. Usage: ttsbuddy status <job_id>", "CLI_ERROR", "JOB_ID_REQUIRED", "Pass an explicit job ID: ttsbuddy status <job_id>.", false, 0)
			missing.action = requiredAction(actionStatus, "job_id")
			return missing
		}
		jobID = lj.JobID
		stderrMsg("Using last job: %s\n", jobID)
	}
	if err := validateJobID(jobID); err != nil {
		return structuredExitError(2, err.Error(), "CLI_ERROR", "INVALID_ARGUMENT", "Use the opaque job ID returned by TTS Buddy.", false, 0)
	}

	client := api.NewClient(resolved.APIURL, resolved.APIKey, Version)

	// Single GET (default)
	if !statusWatch {
		return statusOnce(client, jobID, resolved)
	}

	// --watch: poll until terminal
	return statusPoll(client, jobID, resolved)
}

func statusOnce(client *api.Client, jobID string, resolved *config.ResolvedConfig) error {
	resp, _, err := client.GetStatus(context.Background(), jobID)
	if err != nil {
		if mapped := jobProtocolError(err, jobID, statusAction); mapped != nil {
			return mapped
		}
		return handleStatusErrorWithCredential(err, jobID, resolved.APIKey)
	}
	return renderStatus(resp, jobID, resolved)
}

func statusPoll(client *api.Client, jobID string, resolved *config.ResolvedConfig) error {
	timeout := resolved.PollTimeout
	if statusTimeout != "" {
		timeout = statusTimeout
	}

	dur, err := time.ParseDuration(timeout)
	if err != nil {
		return structuredExitError(2, fmt.Sprintf("invalid timeout value: %s (use Go duration syntax like 30s, 2m, 10m)", timeout), "CLI_ERROR", "INVALID_TIMEOUT", "Use Go duration syntax such as 30s, 2m, or 10m.", false, 0)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	deadline := time.Now().Add(dur)
	delay := 3 * time.Second
	var delayHint *int

	for {
		if time.Now().After(deadline) {
			timedOut := structuredExitError(1, fmt.Sprintf("polling timed out after %s", timeout), "CLI_ERROR", "POLL_TIMEOUT", fmt.Sprintf("Resume with: ttsbuddy status %s --watch", jobID), true, 0)
			timedOut.action = statusAction(jobID)
			return timedOut
		}
		resp, pollStatus, err := client.GetStatus(ctx, jobID)
		if err != nil {
			if mapped := jobProtocolError(err, jobID, statusAction); mapped != nil {
				return mapped
			}
			if isPermanentError(err, pollStatus) {
				return handleStatusErrorWithCredential(err, jobID, resolved.APIKey)
			}
			stderrMsg("Status check failed (HTTP %d), retrying...\n", pollStatus)
			if resp != nil && resp.RetryAfterSeconds != nil {
				delay = time.Duration(*resp.RetryAfterSeconds) * time.Second
				delayHint = resp.RetryAfterSeconds
			} else {
				delay = minDuration(delay*3/2, 15*time.Second)
				delayHint = nil
			}
			if timeoutErr := pollDelayDeadlineError(jobID, deadline, delay, delayHint); timeoutErr != nil {
				timeoutErr.action = statusAction(jobID)
				return timeoutErr
			}
			select {
			case <-ctx.Done():
				if !flagJSON {
					fmt.Fprintf(os.Stderr, "\nInterrupted. Resume with: ttsbuddy status %s --watch\n", jobID)
				}
				interrupted := structuredExitError(130, fmt.Sprintf("interrupted while polling job %s", jobID), "CLI_ERROR", "POLL_INTERRUPTED", fmt.Sprintf("Resume with: ttsbuddy status %s --watch", jobID), true, 0)
				interrupted.action = statusAction(jobID)
				return interrupted
			case <-time.After(delay):
			}
			continue
		}

		switch resp.Status {
		case "completed", "failed", "expired":
			return renderStatus(resp, jobID, resolved)
		case "processing":
			elapsed := time.Since(deadline.Add(-dur))
			stderrMsg("%s elapsed\n", renderProgress(resp, elapsed))
			if resp.RetryAfterSeconds != nil {
				delay = time.Duration(*resp.RetryAfterSeconds) * time.Second
				delayHint = resp.RetryAfterSeconds
			} else {
				delay = minDuration(delay*3/2, 15*time.Second)
				delayHint = nil
			}
		default:
			return &exitError{code: 1, msg: fmt.Sprintf("unexpected job status from API. Job ID: %s", jobID)}
		}
		if timeoutErr := pollDelayDeadlineError(jobID, deadline, delay, delayHint); timeoutErr != nil {
			timeoutErr.action = statusAction(jobID)
			return timeoutErr
		}

		select {
		case <-ctx.Done():
			if !flagJSON {
				fmt.Fprintf(os.Stderr, "\nInterrupted. Resume with: ttsbuddy status %s --watch\n", jobID)
			}
			return structuredExitError(130, fmt.Sprintf("interrupted while polling job %s", jobID), "CLI_ERROR", "POLL_INTERRUPTED", fmt.Sprintf("Resume with: ttsbuddy status %s --watch", jobID), true, 0)
		case <-time.After(delay):
		}
	}
}

func renderStatus(resp *api.TTSResponse, jobID string, resolved *config.ResolvedConfig) error {
	if resp == nil {
		return structuredExitError(1, "job status response was empty", "CLI_ERROR", "INVALID_RESPONSE", fmt.Sprintf("Retry: ttsbuddy status %s", jobID), true, 0)
	}
	switch resp.Status {
	case "completed", "processing", "failed", "expired":
	default:
		return unknownJobStatus(jobID)
	}
	if resp.Status == "failed" || resp.Status == "expired" {
		// Terminal failures use the same sanitized recovery envelope in human
		// and JSON modes; successful response shapes remain unchanged.
		mapped := classifyTerminalResponse(resp, jobID)
		if mapped.action == nil {
			mapped.action = submissionRetryAction()
		}
		return mapped
	}
	if resp.Status == "completed" {
		if err := validateCompletedAudioURL(resp, resolved); err != nil {
			return err
		}
	}

	if flagJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(api.PublicTTSResponse(resp))
	}

	switch resp.Status {
	case "completed":
		fmt.Fprintf(os.Stderr, "Job %s: completed\n", jobID)
		if resp.AudioURL != "" {
			fmt.Fprintf(os.Stderr, "Audio URL: %s\n", resp.AudioURL)
		}
		if resp.Audio != nil {
			if resp.Audio.DurationSeconds != nil {
				fmt.Fprintf(os.Stderr, "Duration: %.1fs%s\n", *resp.Audio.DurationSeconds, metadataSourceSuffix(normalizeMetadataSource(resp.Audio.DurationSource)))
			}
			if resp.Audio.ExpiresAt != "" {
				fmt.Fprintf(os.Stderr, "Expires: %s\n", resp.Audio.ExpiresAt)
			}
		}
		renderCompletionSummary(resp, 0)
		if resp.Billing != nil && resp.Billing.MonthlyMinutesUsed != nil {
			fmt.Fprintf(os.Stderr, "Usage: %.1f min used", *resp.Billing.MonthlyMinutesUsed)
			if resp.Billing.MonthlyMinutesLimit != nil {
				fmt.Fprintf(os.Stderr, " / %.0f min limit", *resp.Billing.MonthlyMinutesLimit)
			}
			fmt.Fprintln(os.Stderr)
		}
		return nil

	case "processing":
		fmt.Fprintf(os.Stderr, "Job %s: still processing\n", jobID)
		fmt.Fprintf(os.Stderr, "Check again with: ttsbuddy status %s\n", jobID)
		fmt.Fprintf(os.Stderr, "Or poll until done: ttsbuddy status %s --watch\n", jobID)
		return nil

	default:
		return &exitError{code: 1, msg: fmt.Sprintf("Job %s: unknown status returned by API", jobID)}
	}
}

func handleStatusErrorWithCredential(err error, jobID, credential string) error {
	var apiErr *api.APIResponseError
	if isAPIErr(err, &apiErr) {
		if apiErr.ErrorCode() == api.ErrNotFound {
			mapped := structuredExitError(1, fmt.Sprintf("job not found: %s", jobID), "CLI_ERROR", "JOB_NOT_FOUND", fmt.Sprintf("Check the job ID and retry: ttsbuddy status %s", jobID), false, 0)
			mapped.serverCode = api.ErrNotFound
			mapped.action = statusAction(jobID)
			return mapped
		}
		mapped := classifyAPIErrorWithCredential(err, apiErr.StatusCode, "", credential)
		if mapped.reason == "RATE_LIMITED" || mapped.reason == "SERVICE_ERROR" {
			mapped.nextAction = fmt.Sprintf("Wait for the provided retry delay or bounded backoff, then retry: ttsbuddy status %s", jobID)
		}
		if mapped.action == nil {
			mapped.action = statusAction(jobID)
		}
		return mapped
	}
	mapped := structuredExitError(1, "checking job status failed", "CLI_ERROR", "TRANSPORT_ERROR", fmt.Sprintf("Retry: ttsbuddy status %s", jobID), true, 0)
	mapped.action = statusAction(jobID)
	return mapped
}

func isAPIErr(err error, target **api.APIResponseError) bool {
	return err != nil && asAPIErr(err, target)
}

func asAPIErr(err error, target **api.APIResponseError) bool {
	type unwrapper interface{ Unwrap() error }
	if e, ok := err.(*api.APIResponseError); ok {
		*target = e
		return true
	}
	if u, ok := err.(unwrapper); ok {
		return asAPIErr(u.Unwrap(), target)
	}
	return false
}

func unknownJobStatus(jobID string) *exitError {
	if jobID == "" {
		return structuredExitError(1, "unknown status returned by API", "CLI_ERROR", "INVALID_RESPONSE", "Check the original request before submitting again.", false, 0)
	}
	mapped := structuredExitError(1, fmt.Sprintf("Job %s: unknown status returned by API", jobID), "CLI_ERROR", "INVALID_RESPONSE", fmt.Sprintf("Retry: ttsbuddy status %s", jobID), true, 0)
	mapped.action = statusAction(jobID)
	return mapped
}
