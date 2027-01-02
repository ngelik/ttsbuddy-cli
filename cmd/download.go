package cmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/spf13/cobra"
)

var downloadOutput, downloadOutputDir, downloadTimeout string

var downloadCmd = &cobra.Command{
	Use:          "download <job_id>",
	Short:        "Download audio for an existing completed job",
	SilenceUsage: true,
	Args:         exactArgs(1),
	PreRunE: func(cmd *cobra.Command, _ []string) error {
		if flagJSON && downloadOutput == "-" {
			return speechUsage("--json and --output - are mutually exclusive (both write to stdout)")
		}
		return nil
	},
	RunE: runDownload,
}

func init() {
	outputFlags(downloadCmd, &downloadOutput, &downloadOutputDir, &downloadTimeout)
	rootCmd.AddCommand(downloadCmd)
}

func runDownload(cmd *cobra.Command, args []string) error {
	if api.CandidateAudioEnabled() && (downloadOutput == "" || downloadOutput == "-") {
		return speechUsage("candidate download requires explicit file output")
	}
	resolved := resolvedCfg
	if err := jobAuthError(resolved); err != nil {
		if resolved != nil {
			err.action = authenticateAction()
		}
		return err
	}
	applyOutputFlags(cmd, resolved, downloadOutputDir, downloadTimeout)
	jobID := args[0]
	if timeout, err := time.ParseDuration(resolved.PollTimeout); err != nil || timeout <= 0 {
		return invalidJobTimeout(resolved.PollTimeout).withJobAction(retryDownload(jobID))
	}
	if err := jobIDError(jobID); err != nil {
		return err
	}
	client := api.NewClient(resolved.APIURL, resolved.APIKey, Version)
	ctx, stop := jobContext()
	defer stop()

	resp, status, err := client.GetStatus(ctx, jobID)
	if err == nil {
		return handleDownloadStatus(ctx, client, resp, resolved, jobID)
	}
	if mapped := jobProtocolError(err, jobID, retryDownload); mapped != nil {
		return mapped
	}
	if ctx.Err() != nil {
		return cliError(130, "interrupted while checking job "+jobID, "DOWNLOAD_INTERRUPTED", "Resume with: ttsbuddy download "+jobID, true).withJobAction(retryDownload(jobID))
	}
	return handleDownloadStatusErrorWithCredential(err, status, jobID, resolved.APIKey)
}

func handleDownloadStatus(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig, jobID string) error {
	message := emptyJob
	if resp != nil {
		finish := func(done *api.TTSResponse) error { return runCompletedDownload(ctx, client, done, resolved, jobID) }
		switch resp.Status {
		case "completed":
			return finish(resp)
		case "processing":
			return pollUntilComplete(ctx, client, jobID, resp.RetryAfterSeconds, resolved, finish, retryDownload, pollWindow{})
		case "failed", "expired":
			return jobFailure(resp, jobID)
		}
		message = unexpectedJob + jobID
	}
	return invalidJobResponse(message, "download "+jobID).withJobAction(retryDownload(jobID))
}

func handleDownloadStatusErrorWithCredential(err error, status int, jobID, credential string) error {
	return jobRequestError(err, status, jobID, credential, true)
}

func retryDownload(id string) *api.CLIAction { return downloadAction(id, downloadOutput) }

func runCompletedDownload(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig, jobID string) error {
	if resp == nil {
		return invalidJobResponse(emptyJob, "download "+jobID)
	}
	if err := validateCompletedAudioURL(resp, resolved); err != nil {
		return err
	}

	return saveSpeechAudio(ctx, client, resp, resolved, jobID, downloadOutput, true)
}

func saveSpeechAudio(ctx context.Context, client *api.Client, resp *api.TTSResponse, cfg *config.ResolvedConfig,
	id, output string, showProgress bool) error {
	label := ""
	if showProgress && output != "-" {
		label = "Downloading audio..."
	}
	spin := speechSpinner(label)
	result, err := downloadCompletedAudio(ctx, client, resp, cfg, output)
	spin.Stop()
	if err != nil {
		return wrapDownloadFailure(ctx, id, output, resp.AudioURL, err)
	}
	if result == nil {
		return nil
	}

	if flagJSON {
		payload, err := responseWithDownload(resp, result)
		if err != nil {
			return &exitError{code: 1, msg: "encoding download result", err: err}
		}
		return writeCompactJSON(payload)
	}
	stderrMsg("Saved to %s\n", result.Path)
	renderTranslationMeta(resp)
	renderCompletionSummary(resp, result.Bytes)
	return nil
}

type downloadResult struct {
	Path  string
	Bytes int64
}

func downloadCompletedAudio(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig, output string) (*downloadResult, error) {
	if output == "-" {
		return nil, downloadToStdout(ctx, resp.AudioURL, resolved.APIURL)
	}
	if output == "" {
		voice := resolved.Voice
		if resp.Audio != nil {
			voice = cmp.Or(resp.Audio.Voice, voice)
		}
		output = api.AutoFilename(api.PublicVoiceID(voice), resolved.OutputDir)
		absPath, _ := filepath.Abs(output)
		absDir, _ := filepath.Abs(resolved.OutputDir)
		if !strings.HasPrefix(absPath, absDir+string(filepath.Separator)) && absPath != absDir {
			return nil, speechUsage("output path %s escapes output directory %s", output, resolved.OutputDir)
		}
	}
	dir := filepath.Dir(output)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, speechUsage("output directory does not exist: %s", dir)
	}
	bytesWritten, err := client.DownloadAudioWithSize(ctx, resp.AudioURL, output)
	if err != nil {
		return nil, err
	}
	absPath, _ := filepath.Abs(output)
	return &downloadResult{Path: cmp.Or(absPath, output), Bytes: bytesWritten}, nil
}

func responseWithDownload(resp *api.TTSResponse, result *downloadResult) (map[string]any, error) {
	data, err := json.Marshal(publicJob(resp))
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	payload["download"] = map[string]any{"path": result.Path, "bytes": result.Bytes}
	return payload, nil
}

func wrapDownloadFailure(ctx context.Context, jobID, outputPath, audioURL string, err error) error {
	e, ok := err.(*exitError)
	switch {
	case api.CandidateAudioEnabled():
		e = cliError(1, "candidate download failed", "DOWNLOAD_FAILED", "Check the original task before requesting another ticket.", false)
	case ok && e.code == 130, errors.Is(err, context.Canceled), ctx != nil && ctx.Err() != nil:
		resume := "Resume with: ttsbuddy download " + jobID
		if !ok || e.code != 130 {
			e = cliError(130, "interrupted while downloading job "+jobID, "DOWNLOAD_INTERRUPTED", resume, true)
		}
		e.nextAction = resume
		return e.withJobAction(interruptedDownloadAction(jobID, outputPath))
	case ok:
		return e
	default:
		e = cliError(1, "download failed", "DOWNLOAD_FAILED", "Retry download for job "+jobID+".", true)
		e.err = &downloadFailure{err: err, audioURL: audioURL}
	}
	return e.withJobAction(downloadAction(jobID, outputPath))
}
