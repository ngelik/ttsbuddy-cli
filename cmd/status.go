package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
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
	RunE: runStatus,
}

func init() {
	f := statusCmd.Flags()
	f.BoolVar(&statusWatch, "watch", false, "poll until terminal state or timeout")
	f.StringVar(&statusTimeout, "timeout", "", "poll timeout for --watch (default: 10m)")
	rootCmd.AddCommand(statusCmd)
}

func runStatus(_ *cobra.Command, args []string) error {
	resolved := resolvedCfg
	if err := jobAuthError(resolved); err != nil {
		return err
	}
	const passID = "Pass an explicit job ID: ttsbuddy status <job_id>."
	var jobID string
	if len(args) > 0 {
		jobID = args[0]
	} else {
		lj, ljErr := config.LoadLastJob()
		if ljErr != nil {
			return cliError(1, "could not read the last job", "LOCAL_STATE_ERROR", passID, false)
		}
		if lj == nil {
			return cliError(2, "no job ID provided and no recent job found. Usage: ttsbuddy status <job_id>", "JOB_ID_REQUIRED", passID, false).withJobAction(requiredAction(actionStatus, "job_id"))
		}
		jobID = lj.JobID
		stderrMsg("Using last job: %s\n", jobID)
	}
	if err := jobIDError(jobID); err != nil {
		return err
	}
	client := api.NewClient(resolved.APIURL, resolved.APIKey, Version)

	if statusWatch {
		return statusPoll(client, jobID, resolved)
	}
	return statusOnce(client, jobID, resolved)
}

func statusOnce(client *api.Client, jobID string, resolved *config.ResolvedConfig) error {
	resp, _, err := client.GetStatusMetadata(context.Background(), jobID)
	if err == nil {
		return renderStatus(resp, jobID, resolved)
	}
	if e := jobProtocolError(err, jobID, statusAction); e != nil {
		return e
	}
	return handleStatusErrorWithCredential(err, jobID, resolved.APIKey)
}

func statusPoll(client *api.Client, jobID string, resolved *config.ResolvedConfig) error {
	cfg := *resolved
	cfg.PollTimeout = cmp.Or(statusTimeout, cfg.PollTimeout)
	timeout, err := time.ParseDuration(cfg.PollTimeout)
	if err != nil {
		return invalidJobTimeout(cfg.PollTimeout)
	}
	ctx, stop := jobContext()
	defer stop()
	return pollJob(ctx, client, jobID, &cfg, timeout, nil, nil, func(r *api.TTSResponse) error {
		return renderStatus(r, jobID, resolved)
	}, statusAction, pollWindow{})
}

func jobIDError(id string) *exitError {
	if err := validateJobID(id); err != nil {
		return cliError(2, err.Error(), "INVALID_ARGUMENT", "Use the opaque job ID returned by TTS Buddy.", false)
	}
	return nil
}

const (
	emptyJob      = "job status response was empty"
	unexpectedJob = "unexpected job status from API. Job ID: "
)

func invalidJobResponse(message, command string) *exitError {
	return cliError(1, message, "INVALID_RESPONSE", "Retry: ttsbuddy "+command, true)
}

func printStatus(format string, args ...any) { fmt.Fprintf(os.Stderr, format, args...) }

// Candidate delivery tickets stay private in all job output.
func publicJob(resp *api.TTSResponse) *api.TTSResponse {
	public := api.PublicTTSResponse(resp)
	if public != nil && api.CandidateAudioEnabled() {
		public.AudioURL, public.StatusURL = "", ""
	}
	return public
}

func renderStatus(resp *api.TTSResponse, jobID string, resolved *config.ResolvedConfig) error {
	if resp == nil {
		return invalidJobResponse(emptyJob, "status "+jobID)
	}
	candidate := api.CandidateAudioEnabled()
	switch resp.Status {
	case "failed", "expired":
		return jobFailure(resp, jobID)
	case "processing", "completed":
	default:
		return unknownJobStatus(jobID)
	}
	completed := resp.Status == "completed"
	if completed && !candidate {
		if err := validateCompletedAudioURL(resp, resolved); err != nil {
			return err
		}
	}
	if flagJSON {
		var action *api.CLIAction
		if candidate && completed {
			action = downloadAction(jobID, jobID+".mp3")
		}
		return display.PrintJSON(struct {
			*api.TTSResponse
			Action *api.CLIAction `json:"action,omitempty"`
		}{publicJob(resp), action})
	}
	if !completed {
		printStatus("Job %[1]s: still processing\nCheck again with: ttsbuddy status %[1]s\nOr poll until done: ttsbuddy status %[1]s --watch\n", jobID)
		return nil
	}
	printStatus("Job %s: completed\n", jobID)
	if candidate {
		printStatus("Download: ttsbuddy download %s --output %s.mp3\n", jobID, jobID)
	} else if resp.AudioURL != "" {
		printStatus("Audio URL: %s\n", resp.AudioURL)
	}
	if audio := resp.Audio; audio != nil {
		if audio.DurationSeconds != nil {
			printStatus("Duration: %.1fs%s\n", *audio.DurationSeconds, metadataSourceSuffix(audio.DurationSource))
		}
		if audio.ExpiresAt != "" {
			printStatus("Expires: %s\n", audio.ExpiresAt)
		}
	}
	renderCompletionSummary(resp, 0)
	if billing := resp.Billing; billing != nil && billing.MonthlyMinutesUsed != nil {
		printStatus("Usage: %.1f min used", *billing.MonthlyMinutesUsed)
		if billing.MonthlyMinutesLimit != nil {
			printStatus(" / %.0f min limit", *billing.MonthlyMinutesLimit)
		}
		printStatus("\n")
	}
	return nil
}

func handleStatusErrorWithCredential(err error, jobID, credential string) error {
	return jobRequestError(err, 0, jobID, credential, false)
}

func jobRequestError(err error, status int, id, credential string, download bool) error {
	command, action := "status "+id, statusAction
	if download {
		command, action = "download "+id, retryDownload
	}
	var remote *api.APIResponseError
	var e *exitError
	switch {
	case (download && !errors.As(err, &remote)) || (!download && !isAPIErr(err, &remote)):
		e = cliError(1, "checking job status failed", "TRANSPORT_ERROR", "Retry: ttsbuddy "+command, true)
	case remote.ErrorCode() == api.ErrNotFound:
		e = cliError(1, "job not found: "+id, "JOB_NOT_FOUND", "Check the job ID and retry: ttsbuddy "+command, false)
		e.serverCode = api.ErrNotFound
	default:
		if !download {
			status = remote.StatusCode
		}
		e = classifyAPIErrorWithCredential(err, status, "", credential)
		if download && !e.retryable {
			return e
		}
		if !download && (e.reason == "RATE_LIMITED" || e.reason == "SERVICE_ERROR") {
			e.nextAction = "Wait for the provided retry delay or bounded backoff, then retry: ttsbuddy " + command
		}
	}
	if e.action == nil {
		e.action = action(id)
	}
	return e
}

func isAPIErr(err error, target **api.APIResponseError) bool { return asAPIErr(err, target) }
func asAPIErr(err error, target **api.APIResponseError) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if e, ok := err.(*api.APIResponseError); ok {
			*target = e
			return true
		}
	}
	return false
}

func unknownJobStatus(jobID string) *exitError {
	if jobID == "" {
		return cliError(1, "unknown status returned by API", "INVALID_RESPONSE", "Check the original request before submitting again.", false)
	}
	return invalidJobResponse("Job "+jobID+": unknown status returned by API", "status "+jobID).withJobAction(statusAction(jobID))
}
