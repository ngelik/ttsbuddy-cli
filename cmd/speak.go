package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	urlPkg "net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/ngelik/ttsbuddy-cli/internal/markdown"
	"github.com/ngelik/ttsbuddy-cli/internal/units"
	"github.com/spf13/cobra"
)

var (
	speakFile           string
	speakVoice          string
	speakLanguage       string
	speakSpeed          float64
	speakOutput         string
	speakOutputDir      string
	speakTimeout        string
	speakRaw            bool
	speakNoDownload     bool
	speakIdempotencyKey string
)

var speakCmd = &cobra.Command{
	Use:   "speak [text]",
	Short: "Convert text to speech",
	Long: `Convert text to speech using the TTSBuddy API.

Input can be provided as:
  ttsbuddy speak "Hello world"     Inline text argument
  ttsbuddy speak -f article.md     Read from file (.md files auto-preprocessed)
  ttsbuddy speak -                 Read from stdin`,

	Args:         maxArgs(1),
	SilenceUsage: true,

	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Validate conflicting flags
		if flagJSON && speakOutput == "-" {
			return &exitError{code: 2, msg: "--json and -o - are mutually exclusive (both write to stdout)"}
		}
		if speakNoDownload && speakOutput != "" {
			return &exitError{code: 2, msg: "--no-download and --output are mutually exclusive"}
		}
		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		return runSpeak(cmd, args)
	},
}

func init() {
	speakCmd.Flags().StringVarP(&speakFile, "file", "f", "", "read text from file")
	speakCmd.Flags().StringVarP(&speakVoice, "voice", "v", "", "voice ID (English default: voice:en-us-heart)")
	speakCmd.Flags().StringVarP(&speakLanguage, "language", "l", "", "narration language code (e.g. en, fr, de, ja, ko)")
	speakCmd.Flags().Float64VarP(&speakSpeed, "speed", "s", 0, "speed 0.5-1.5 (ru_m/ru_f: 0.8-1.5, default: 1.2)")
	speakCmd.Flags().StringVarP(&speakOutput, "output", "o", "", "output file (- for stdout)")
	speakCmd.Flags().StringVar(&speakOutputDir, "output-dir", "", "directory for auto-named files")
	speakCmd.Flags().StringVar(&speakTimeout, "timeout", "", "poll timeout (e.g. 30s, 2m, 10m)")
	speakCmd.Flags().BoolVar(&speakRaw, "raw", false, "skip markdown preprocessing")
	speakCmd.Flags().BoolVar(&speakNoDownload, "no-download", false, "print audio URL instead of downloading")
	speakCmd.Flags().StringVar(&speakIdempotencyKey, "idempotency-key", "", "override auto-generated idempotency key")

	rootCmd.AddCommand(speakCmd)
}

func submissionRetryConfig() api.RetryConfig {
	cfg := api.DefaultRetryConfig()
	cfg.PreserveKey = speakIdempotencyKey != ""
	if api.CandidateAudioEnabled() {
		cfg.MaxRetries = 0
	}
	return cfg
}

func checkCandidateSubmission() error {
	if api.CandidateAudioEnabled() && (speakIdempotencyKey == "" || speakOutput == "-" || (!flagJSON && !speakNoDownload && speakOutput == "")) {
		return &exitError{code: 2, msg: "candidate requires a request key and explicit file output or metadata-only mode"}
	}
	return nil
}

func runSpeak(cmd *cobra.Command, args []string) error {
	if err := checkCandidateSubmission(); err != nil {
		return err
	}
	// 1. Use resolved config from root PersistentPreRunE, then apply speak-specific flags
	resolved := resolvedCfg
	if resolved == nil {
		return structuredExitError(1, "config not loaded", "CLI_ERROR", "INVALID_CONFIGURATION", "Run ttsbuddy doctor.", false, 0)
	}

	// Apply speak-specific flag overrides
	if cmd.Flags().Changed("voice") {
		resolved.Voice = speakVoice
	}
	languageExplicit := cmd.Flags().Changed("language")
	if languageExplicit {
		resolved.Language = speakLanguage
	}
	if cmd.Flags().Changed("speed") {
		resolved.Speed = speakSpeed
	}
	if cmd.Flags().Changed("output-dir") {
		resolved.OutputDir = speakOutputDir
	}
	if cmd.Flags().Changed("timeout") {
		resolved.PollTimeout = speakTimeout
	}

	if resolved.APIKey == "" {
		if resolved.CLISessionExpired {
			return structuredExitError(1, "CLI session has expired. "+authMethodSuggestion, "CLI_ERROR", "SESSION_EXPIRED", authMethodSuggestion, false, 0)
		}
		return structuredExitError(2, missingAPIKeyMessage, "CLI_ERROR", "AUTH_REQUIRED", authMethodSuggestion, false, 0)
	}

	// 2. Read input text (fromStdin true when input came from pipe or explicit "-")
	text, inputFile, fromStdin, err := readInput(args, speakFile)
	if err != nil {
		return err
	}

	// 3. Markdown preprocessing (before validation so stripped size is checked, not raw)
	if !speakRaw && inputFile != "" && isMarkdownFile(inputFile) {
		text = markdown.Strip(text)
		stderrMsg("Preprocessed markdown from %s\n", filepath.Base(inputFile))
	}

	if strings.TrimSpace(text) == "" {
		return &exitError{code: 2, msg: "no text provided"}
	}

	inputUnits := units.UTF16Units(strings.TrimSpace(text))
	if inputUnits > 500_000 {
		return &exitError{code: 2, msg: fmt.Sprintf("input exceeds 500,000 UTF-16 code units (%d units). Split into smaller chunks.", inputUnits)}
	}

	// 4. Resolve voice and speed
	voice := resolved.Voice
	if resolved.VoiceDefaulted && !cmd.Flags().Changed("voice") {
		voice = submissionDefaultVoice(resolved)
	}
	speed := resolved.Speed
	language := config.NormalizeLanguageCode(resolved.Language)

	// Speed validation
	if speed < 0.5 || speed > 1.5 {
		return &exitError{code: 2, msg: fmt.Sprintf("speed must be between 0.5 and 1.5 (got %.2f)", speed)}
	}

	if language != "" && !config.IsValidLanguageCode(language) {
		return &exitError{code: 2, msg: fmt.Sprintf("invalid language code: %s", language)}
	}

	if language == "" {
		language = config.DefaultLanguage
	}
	identityLanguage := language
	voice, language, err = resolveSubmissionVoice(cmd.Context(), resolved, voice, language, speed, resolved.VoiceDefaulted && !cmd.Flags().Changed("voice"))
	if err != nil {
		return err
	}

	// 5. Generate idempotency key
	// Stdin gets a random UUID (content may differ between pipe invocations).
	// File/arg gets a deterministic content hash (safe to retry same input).
	idemKey := speakIdempotencyKey
	if idemKey == "" {
		if fromStdin {
			idemKey = api.GenerateFromStdin()
		} else {
			idemKey = api.GenerateFromContent(text, voice, speed, identityLanguage)
		}
	}

	// 6. Create API client
	client := api.NewClientWithExecutionContext(resolved.APIURL, resolved.APIKey, Version, resolvedExecutionContext)

	// 7. Set up context with SIGINT handling
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// 8. Submit with retry
	req := api.SpeakRequest{
		Text:     text,
		Voice:    voice,
		Speed:    speed,
		Language: language,
	}

	spin := display.New()
	if !flagJSON && !flagQuiet {
		spin.Start("Submitting TTS request...")
	}

	retryResult := api.WithRetryResult(ctx, submissionRetryConfig(), func(key string) (*api.TTSResponse, int, error) {
		return client.Speak(ctx, req, key)
	}, idemKey)
	resp, status, err := retryResult.Response, retryResult.Status, retryResult.Err

	if err != nil {
		spin.Stop()
		interrupted := ctx.Err() != nil
		if interrupted && !api.IsJobPersistenceFailure(resp) && !flagJSON {
			fmt.Fprintln(os.Stderr, "\nInterrupted.")
		}
		mapped := classifySubmissionFailure(retryResult, interrupted, resolved.APIKey, "interrupted while submitting the request")
		if mapped.reason == "REQUEST_INTERRUPTED" {
			mapped.action = submissionRetryAction()
		}
		return mapped
	}
	spin.Stop()

	// Save last job for any accepted request (both sync and async)
	if resp.JobID != "" {
		if err := config.SaveLastJob(resp.JobID); err != nil {
			stderrMsg("Warning: could not save job ID: %v\n", err)
		}
	}

	refreshStaleLink := speakIdempotencyKey == "" && !fromStdin && !flagJSON && !speakNoDownload
	return handleSpeakResponse(ctx, client, resp, status, resolved, refreshStaleLink)
}

// The public CLI demo returns an existing recording for its fixed examples.
func isRecordedDemo(settings *config.ResolvedConfig) bool {
	return settings.APIKey == "ttsb_demo_cli" && doctorMode(settings.APIURL) == "demo"
}

func submissionDefaultVoice(settings *config.ResolvedConfig) string {
	if isRecordedDemo(settings) {
		return "st_m1"
	}
	return config.DefaultVoiceForLanguage(settings.Language)
}

func validSubmissionVoice(settings *config.ResolvedConfig, voice, language string, speed float64) bool {
	if isRecordedDemo(settings) {
		return voice == "st_m1" && language == "en" && (speed == 0 || speed == 1)
	}
	return api.IsRetainedVoiceLanguagePair(voice, language)
}

func handleSpeakResponse(ctx context.Context, client *api.Client, resp *api.TTSResponse, status int, resolved *config.ResolvedConfig, refreshStaleLink bool) error {
	switch {
	case resp.Status == "completed":
		return finishSpeak(ctx, client, resp, resolved, refreshStaleLink)

	case resp.Status == "expired":
		return structuredExitError(1, "audio file has expired and been deleted. Submit a new request.", "CLI_ERROR", "AUDIO_EXPIRED", "Submit a new request with a fresh idempotency key.", false, 0)

	case resp.Status == "failed":
		return classifyTerminalResponse(resp, "")

	case status == 202 || resp.Status == "processing":
		renderTranslationMeta(resp)
		return pollUntilComplete(ctx, client, resp.JobID, resp.RetryAfterSeconds, resolved, func(done *api.TTSResponse) error {
			return finishSpeak(ctx, client, done, resolved, refreshStaleLink)
		}, statusAction)

	default:
		return unknownJobStatus(resp.JobID)
	}
}

func pollUntilComplete(ctx context.Context, client *api.Client, jobID string, initialDelay *int, resolved *config.ResolvedConfig, onCompleted func(*api.TTSResponse) error, recoveryAction func(string) *api.CLIAction) error {
	spin := display.New()
	if !flagJSON && !flagQuiet {
		shortID := jobID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		spin.Start(fmt.Sprintf("Queued job %s...", shortID))
	}
	defer spin.Stop()

	// Parse timeout — fail fast on invalid values instead of silently defaulting
	timeout, err := time.ParseDuration(resolved.PollTimeout)
	if err != nil {
		invalid := structuredExitError(2, fmt.Sprintf("invalid timeout value: %s (use Go duration syntax like 30s, 2m, 10m)", resolved.PollTimeout), "CLI_ERROR", "INVALID_TIMEOUT", "Use Go duration syntax such as 30s, 2m, or 10m.", false, 0)
		invalid.action = recoveryAction(jobID)
		return invalid
	}

	deadline := time.Now().Add(timeout)

	delay, delayHint := nextPollDelay(0, initialDelay)

	for {
		// Check timeout
		if time.Now().After(deadline) {
			timedOut := structuredExitError(1, fmt.Sprintf("polling timed out after %s. Resume with: ttsbuddy status %s", resolved.PollTimeout, jobID), "CLI_ERROR", "POLL_TIMEOUT", fmt.Sprintf("Resume with: ttsbuddy status %s", jobID), true, 0)
			timedOut.action = recoveryAction(jobID)
			return timedOut
		}
		if timeoutErr := pollDelayDeadlineError(jobID, deadline, delay, delayHint); timeoutErr != nil {
			timeoutErr.action = recoveryAction(jobID)
			return timeoutErr
		}

		// Wait
		select {
		case <-ctx.Done():
			// SIGINT: print resume info
			if !flagJSON {
				fmt.Fprintf(os.Stderr, "\nInterrupted. Resume with: ttsbuddy status %s\n", jobID)
			}
			interrupted := structuredExitError(130, fmt.Sprintf("interrupted while polling job %s", jobID), "CLI_ERROR", "POLL_INTERRUPTED", fmt.Sprintf("Resume with: ttsbuddy status %s", jobID), true, 0)
			interrupted.action = recoveryAction(jobID)
			return interrupted
		case <-time.After(delay):
		}

		// A suspended process may have resumed after the requested timeout.
		if !time.Now().Before(deadline) {
			continue
		}
		resp, pollStatus, err := client.GetStatus(ctx, jobID)
		if err != nil {
			if mapped := jobProtocolError(err, jobID, recoveryAction); mapped != nil {
				return mapped
			}
			if isPermanentError(err, pollStatus) {
				// A permanent response is authoritative. Preserve classifier
				// actions (for example authenticate/account/input correction)
				// rather than replacing them with a known-job recovery command.
				mapped := classifyAPIErrorWithCredential(err, pollStatus, "", resolved.APIKey)
				if pollStatus == http.StatusUnauthorized || pollStatus == http.StatusForbidden {
					// Keep the accepted ID even when renewing access must come first.
					// Never take it from a rejected response or the shared last-job file.
					if mapped.details == nil {
						mapped.details = make(map[string]any)
					}
					mapped.details["job_id"] = jobID
				}
				return mapped
			}
			stderrMsg("Status check failed (HTTP %d), retrying...\n", pollStatus)
			delay, delayHint = nextStatusDelay(delay, resp)
			continue
		}

		switch resp.Status {
		case "completed":
			return onCompleted(resp)
		case "expired":
			expired := structuredExitError(1, fmt.Sprintf("job %s: audio file has expired. Submit a new request.", jobID), "CLI_ERROR", "AUDIO_EXPIRED", "Submit a new request with a fresh idempotency key.", false, 0)
			expired.action = submissionRetryAction()
			return expired
		case "failed":
			// Terminal failures use their own classifier action (if any),
			// never a download/status recovery for the already-finished job.
			failed := classifyTerminalResponse(resp, jobID)
			if failed.action == nil {
				failed.action = submissionRetryAction()
			}
			return failed
		case "processing":
			delay, delayHint = nextStatusDelay(delay, resp)
			elapsed := time.Since(deadline.Add(-timeout))
			spin.Update(renderProgress(resp, elapsed))
		default:
			unexpected := unknownJobStatus(jobID)
			unexpected.action = recoveryAction(jobID)
			return unexpected
		}
	}
}

func nextStatusDelay(previous time.Duration, resp *api.TTSResponse) (time.Duration, *int) {
	if resp == nil {
		return nextPollDelay(previous, nil)
	}
	return nextPollDelay(previous, resp.RetryAfterSeconds)
}

// Server hints are lower bounds, never an instruction to poll continuously.
// Cap the local backoff before multiplying, since a valid hint can be huge.
func nextPollDelay(previous time.Duration, hint *int) (time.Duration, *int) {
	const capDelay = 15 * time.Second
	delay := 3 * time.Second
	if previous > 0 {
		delay = minDuration(minDuration(previous, capDelay)*3/2, capDelay)
	} else if hint != nil {
		delay = 2 * time.Second
	}
	if hint != nil && *hint > 0 {
		server := time.Duration(*hint) * time.Second
		if server >= delay {
			return server, hint
		}
	}
	return delay, nil
}

func pollDelayDeadlineError(jobID string, deadline time.Time, delay time.Duration, retryAfter *int) *exitError {
	remaining := time.Until(deadline)
	if delay < remaining {
		return nil
	}
	next := fmt.Sprintf("Resume with: ttsbuddy status %s", jobID)
	message := fmt.Sprintf("polling timed out before the next status check for job %s; %s", jobID, next)
	retrySeconds := 0
	if retryAfter != nil && *retryAfter >= 0 {
		retrySeconds = *retryAfter
	}
	return structuredExitError(1, message, "CLI_ERROR", "POLL_TIMEOUT", next, true, retrySeconds)
}

func handleCompleted(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig) error {
	// Validate audio_url BEFORE emitting JSON — ensures --json never returns
	// exit 0 with an unusable payload. Execute() handles JSON error output.
	if err := validateCompletedAudioURL(resp, resolved); err != nil {
		return err
	}

	if api.CandidateAudioEnabled() && (speakNoDownload || speakOutput == "") {
		return renderStatus(resp, resp.JobID, resolved)
	}
	// Bare --json mode keeps the response shape and does not download.
	// An explicit output path opts into download metadata below.
	if flagJSON && speakOutput == "" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(api.PublicTTSResponse(resp))
	}

	// --no-download: just show URL
	if speakNoDownload {
		fmt.Fprintln(os.Stderr, resp.AudioURL)
		renderTranslationMeta(resp)
		renderCompletionSummary(resp, 0)
		return nil
	}

	result, err := downloadCompletedAudio(ctx, client, resp, resolved, speakOutput)
	if err != nil {
		return wrapDownloadFailure(ctx, resp.JobID, speakOutput, resp.AudioURL, err)
	}
	// -o - writes the raw MP3 directly and has no JSON metadata mode.
	if result == nil {
		return nil
	}

	if flagJSON {
		payload, err := responseWithDownload(resp, result)
		if err != nil {
			return &exitError{code: 1, msg: "encoding download result", err: err}
		}
		return json.NewEncoder(os.Stdout).Encode(payload)
	}

	stderrMsg("Saved to %s\n", result.Path)
	renderTranslationMeta(resp)
	renderCompletionSummary(resp, result.Bytes)

	return nil
}

// A failed transfer does not mean synthesis failed. An expired signed URL
// may be refreshed once for the accepted job. Never submit another job here.
func finishSpeak(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig, refreshStaleLink bool) error {
	err := handleCompleted(ctx, client, resp, resolved)
	var status *api.DownloadStatusError
	if refreshStaleLink && ctx.Err() == nil && errors.As(err, &status) {
		switch status.StatusCode {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound:
			fresh, _, readErr := client.GetStatus(ctx, resp.JobID)
			if readErr == nil && fresh.Status == "completed" && fresh.AudioURL != "" && fresh.AudioURL != resp.AudioURL {
				err = handleCompleted(ctx, client, fresh, resolved)
			}
		}
	}
	if err != nil {
		printDownloadFailure(err)
	}
	return err
}

func printDownloadFailure(err error) {
	var dl *downloadFailure
	if !errors.As(err, &dl) || dl.audioURL == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "Download failed: %s\nAudio URL: %s\n", redactDownloadErrorForDisplay(dl.err, dl.audioURL), redactURLForDisplay(dl.audioURL))
}

func redactURLForDisplay(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := urlPkg.Parse(rawURL)
	if err != nil {
		return "(invalid URL)"
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String()
}

func redactDownloadErrorForDisplay(err error, audioURL string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	redacted := redactURLForDisplay(audioURL)
	for _, sensitive := range sensitiveURLVariants(audioURL) {
		if sensitive == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, sensitive, redacted)
	}
	return msg
}

func sensitiveURLVariants(rawURL string) []string {
	if rawURL == "" {
		return nil
	}
	variants := []string{rawURL}
	u, err := urlPkg.Parse(rawURL)
	if err != nil {
		return variants
	}
	withoutFragment := *u
	withoutFragment.Fragment = ""
	if v := withoutFragment.String(); v != rawURL {
		variants = append(variants, v)
	}
	if v := u.Redacted(); v != rawURL {
		variants = append(variants, v)
	}
	withoutFragmentRedacted := withoutFragment.Redacted()
	if withoutFragmentRedacted != rawURL && withoutFragmentRedacted != withoutFragment.String() {
		variants = append(variants, withoutFragmentRedacted)
	}
	if u.User != nil {
		masked := u.Scheme + "://" + u.User.Username() + ":***@" + u.Host + u.RequestURI()
		if u.Fragment != "" {
			variants = append(variants, masked+"#"+u.Fragment)
		}
		variants = append(variants, masked)
	}
	return variants
}

type downloadFailure struct {
	err      error
	audioURL string
}

func (e *downloadFailure) Error() string {
	return "download failed"
}

func (e *downloadFailure) Unwrap() error {
	return e.err
}

func validateCompletedAudioURL(resp *api.TTSResponse, resolved *config.ResolvedConfig) error {
	if api.CandidateAudioEnabled() {
		if api.ValidateCandidateAudio(resp.AudioURL, resp.JobID) != nil {
			return &exitError{code: 1, msg: "invalid candidate delivery ticket"}
		}
		return nil
	}
	if resp.AudioURL == "" {
		return &exitError{code: 1, msg: "completed but no audio URL in response"}
	}

	apiHost := apiHostFromURL(resolved.APIURL)
	if err := api.ValidateDownloadURL(resp.AudioURL, apiHost); err != nil {
		if strings.HasPrefix(err.Error(), "invalid download URL:") {
			return &exitError{code: 1, msg: "invalid audio URL in API response"}
		}
		return &exitError{code: 1, msg: err.Error()}
	}

	return nil
}

func downloadToStdout(ctx context.Context, audioURL, apiURL string) error {
	apiHost := apiHostFromURL(apiURL)
	if err := api.ValidateDownloadURL(audioURL, apiHost); err != nil {
		return &exitError{code: 1, msg: err.Error()}
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	resp, err := api.OpenDownload(ctx, audioURL, apiHost)
	if err != nil {
		if ctx.Err() != nil {
			if !flagJSON {
				fmt.Fprintln(os.Stderr, "\nInterrupted.")
			}
			return structuredExitError(130, "interrupted while downloading audio", "CLI_ERROR", "DOWNLOAD_INTERRUPTED", "Retry the same request.", true, 0)
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	_, err = api.CopyBounded(os.Stdout, resp.Body, 500*1024*1024)
	if err != nil && ctx.Err() != nil {
		if !flagJSON {
			fmt.Fprintln(os.Stderr, "\nInterrupted.")
		}
		return structuredExitError(130, "interrupted while downloading audio", "CLI_ERROR", "DOWNLOAD_INTERRUPTED", "Retry the same request.", true, 0)
	}
	return err
}

func apiHostFromURL(rawURL string) string {
	u, _ := urlPkg.Parse(rawURL)
	if u == nil {
		return ""
	}
	return u.Hostname()
}

// --- Input helpers ---

// maxInputSize is a byte-level memory safety cap (~2MB to cover 500k UTF-16 units).
// The actual 500k UTF-16-unit limit is enforced after reading.
const maxInputSize = 2*1024*1024 + 1024

func readInput(args []string, filePath string) (text string, inputFile string, fromStdin bool, err error) {
	hasArg := len(args) > 0 && args[0] != "-"
	hasStdin := len(args) > 0 && args[0] == "-"
	hasFile := filePath != ""

	sources := 0
	if hasArg {
		sources++
	}
	if hasStdin {
		sources++
	}
	if hasFile {
		sources++
	}

	if sources == 0 {
		stat, _ := os.Stdin.Stat()
		if (stat.Mode() & os.ModeCharDevice) == 0 {
			t, e := readBounded(os.Stdin)
			return t, "", true, e
		}
		return "", "", false, &exitError{code: 2, msg: "no input provided. Use: ttsbuddy speak \"text\", speak -f <file>, or pipe input"}
	}

	if sources > 1 {
		return "", "", false, &exitError{code: 2, msg: "only one input source allowed (text argument, -f file, or stdin -)"}
	}

	if hasArg {
		return args[0], "", false, nil
	}

	if hasStdin {
		t, e := readBounded(os.Stdin)
		return t, "", true, e
	}

	// File input — open first, then validate on the fd to close TOCTOU gap
	f, openErr := os.Open(filePath)
	if openErr != nil {
		if os.IsNotExist(openErr) {
			return "", "", false, &exitError{code: 2, msg: fmt.Sprintf("file not found: %s", filePath)}
		}
		return "", "", false, &exitError{code: 1, msg: fmt.Sprintf("reading file: %v", openErr)}
	}
	defer func() { _ = f.Close() }()

	info, statErr := f.Stat()
	if statErr != nil {
		return "", "", false, &exitError{code: 1, msg: fmt.Sprintf("reading file: %v", statErr)}
	}
	if !info.Mode().IsRegular() {
		return "", "", false, &exitError{code: 2, msg: fmt.Sprintf("not a regular file: %s", filePath)}
	}

	content, readErr := readBounded(f)
	if readErr != nil {
		return "", "", false, readErr
	}
	return content, filePath, false, nil
}

// readBounded reads from r up to maxInputSize, returning an error if exceeded.
func readBounded(r io.Reader) (string, error) {
	limited := io.LimitReader(r, maxInputSize+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return "", &exitError{code: 1, msg: fmt.Sprintf("reading input: %v", err)}
	}
	if len(data) > maxInputSize {
		return "", &exitError{code: 2, msg: "input too large. The limit is 500,000 characters — split into smaller chunks."}
	}
	return string(data), nil
}

func isMarkdownFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown"
}

// --- Error helpers ---

type exitError struct {
	code              int
	msg               string
	err               error
	jsonPayload       any
	errorCode         string
	serverCode        string
	reason            string
	retryable         bool
	retryAfterSeconds int
	nextAction        string
	action            *api.CLIAction
	idempotencyKey    string
	details           map[string]any
}

func (e *exitError) Error() string { return e.msg }

func (e *exitError) Unwrap() error { return e.err }

func handleAPIError(err error, status int) error {
	return classifyAPIError(err, status)
}

// classifyTerminalResponse routes provider/job terminal states through the
// same recovery contract as HTTP failures, while never copying provider error
// messages into user-facing output.
func classifyTerminalResponse(resp *api.TTSResponse, jobID string) *exitError {
	if resp == nil {
		return structuredExitError(1, "TTS generation failed", "CLI_ERROR", "SERVICE_ERROR", "Retry the same request with --idempotency-key <same-value>.", true, 0)
	}
	if api.IsJobPersistenceFailure(resp) {
		return classifyJobPersistenceFailure(resp)
	}
	status := 200
	if resp.Status == "expired" {
		message := "audio file has expired. Submit a new request."
		if jobID != "" {
			message = fmt.Sprintf("Job %s: audio file has expired. Submit a new request.", jobID)
		}
		return structuredExitError(1, message, "CLI_ERROR", "AUDIO_EXPIRED", "Submit a new request with a fresh idempotency key.", false, 0)
	}
	if resp.Error == nil {
		message := "TTS generation failed"
		if jobID != "" {
			message = fmt.Sprintf("Job %s: TTS generation failed", jobID)
		}
		return structuredExitError(1, message, "CLI_ERROR", "SERVICE_ERROR", "Submit again with a fresh idempotency key after checking the request.", false, 0)
	}
	mapped := classifyAPIError(&api.APIResponseError{StatusCode: status, Response: *resp}, status)
	if jobID != "" {
		mapped.msg = fmt.Sprintf("Job %s: %s", jobID, mapped.msg)
	}
	// A cached terminal failure is definitive for this job. Reusing its key
	// would replay the same failed result, so require a fresh submission key.
	mapped.nextAction = "Submit again with a fresh idempotency key after checking the request."
	mapped.retryable = false
	if api.NeedsNewIdempotencyKey(resp.Error) {
		mapped.nextAction = "Submit again with a fresh idempotency key (for example: --idempotency-key <new-value>)."
		mapped.retryable = false
	}
	return mapped
}

func stderrMsg(format string, a ...interface{}) {
	if flagJSON || flagQuiet {
		return
	}
	fmt.Fprintf(os.Stderr, format, a...)
}

// isPermanentError returns true if the HTTP status indicates a non-retryable error.
// Covers auth (401), forbidden (403), not found (404), and bad request (400).
func isPermanentError(err error, httpStatus int) bool {
	return httpStatus == 400 || httpStatus == 401 || httpStatus == 403 || httpStatus == 404
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
