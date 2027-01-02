package cmd

import (
	"cmp"
	"context"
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
	"unicode/utf8"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/ngelik/ttsbuddy-cli/internal/markdown"
	"github.com/ngelik/ttsbuddy-cli/internal/units"
	"github.com/spf13/cobra"
)

const freshSubmission = "Submit a new request with a fresh idempotency key."

var (
	speakFile, speakVoice, speakLanguage, speakOutput, speakOutputDir, speakTimeout, speakIdempotencyKey string
	speakSpeed                                                                                           float64
	speakRaw, speakNoDownload                                                                            bool
)

var speakCmd = &cobra.Command{
	Use:   "speak [text]",
	Short: "Convert text to speech",
	Long: `Convert text to speech using the TTSBuddy API.

For English or Russian account text, run ttsbuddy capabilities --language en.
Use --delivery auto for stories, poetry or dialogue for explicit styles, or plain
for a neutral reading. Omit delivery for manual edits, pitch and limited SSML.
Select an explicit voice for manual English. Preserve the original text with
--raw for Markdown files with edits or SSML. See meta.speech_controls in --json.

Input can be provided as:
  ttsbuddy speak "Hello world"     Inline text argument
  ttsbuddy speak -f article.md     Read from file (.md files auto-preprocessed)
  ttsbuddy speak -                 Read from stdin`,

	Args:         maxArgs(1),
	SilenceUsage: true,

	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := checkSpeechOutput(cmd, args); err != nil {
			return err
		}
		if speakNoDownload && speakOutput != "" {
			return speechUsage("--no-download and --output are mutually exclusive")
		}
		return nil
	},
	RunE: runSpeak,
}

func checkSpeechOutput(_ *cobra.Command, _ []string) error {
	if flagJSON && speakOutput == "-" {
		return speechUsage("--json and -o - are mutually exclusive (both write to stdout)")
	}
	return nil
}

func init() {
	controlFlags(speakCmd)
	f := speakCmd.Flags()
	f.StringVarP(&speakFile, "file", "f", "", "read text from file")
	f.BoolVar(&speakRaw, "raw", false, "skip markdown preprocessing")
	speechFlags(speakCmd, "voice ID from ttsbuddy voices (defaults to the saved or current language choice)",
		"narration language code (e.g. en, fr, de, ja, ko)", "speed 0.5-1.5 within the supported range for this voice (default: 1.2 if available)")
}

func speechFlags(cmd *cobra.Command, voice, language, speed string) {
	f := cmd.Flags()
	f.StringVarP(&speakVoice, "voice", "v", "", voice)
	f.StringVarP(&speakLanguage, "language", "l", "", language)
	f.Float64VarP(&speakSpeed, "speed", "s", 0, speed)
	outputFlags(cmd, &speakOutput, &speakOutputDir, &speakTimeout)
	f.BoolVar(&speakNoDownload, "no-download", false, "print audio URL instead of downloading")
	f.StringVar(&speakIdempotencyKey, "idempotency-key", "", "override auto-generated idempotency key")
	rootCmd.AddCommand(cmd)
}

func outputFlags(cmd *cobra.Command, path, dir, timeout *string) {
	f := cmd.Flags()
	f.StringVarP(path, "output", "o", "", "output file (- for stdout)")
	f.StringVar(dir, "output-dir", "", "directory for auto-named files")
	f.StringVar(timeout, "timeout", "", "poll timeout (e.g. 30s, 2m, 10m)")
}

func applyOutputFlags(cmd *cobra.Command, cfg *config.ResolvedConfig, dir, timeout string) {
	if cmd.Flags().Changed("output-dir") {
		cfg.OutputDir = dir
	}
	if cmd.Flags().Changed("timeout") {
		cfg.PollTimeout = timeout
	}
}

func jobAuthError(cfg *config.ResolvedConfig) *exitError {
	switch {
	case cfg == nil:
		return cliError(1, "config not loaded", "INVALID_CONFIGURATION", "Run ttsbuddy doctor.", false)
	case cfg.APIKey != "":
		return nil
	case cfg.CLISessionExpired:
		return cliError(1, "CLI session has expired. "+authMethodSuggestion, "SESSION_EXPIRED", authMethodSuggestion, false)
	default:
		return cliError(2, missingAPIKeyMessage, "AUTH_REQUIRED", authMethodSuggestion, false)
	}
}

func speechSpinner(message string) *display.Spinner {
	spin := display.New()
	if !flagJSON && !flagQuiet && message != "" {
		spin.Start(message)
	}
	return spin
}

func validateSpeechSpeed(speed float64) error {
	if !(speed >= api.AcceptedSpeedMin && speed <= api.AcceptedSpeedMax) {
		return speechUsage("speed must be between 0.5 and 1.5 (got %.2f)", speed)
	}
	return nil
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
		return speechUsage("candidate requires a request key and explicit file output or metadata-only mode")
	}
	return nil
}

func jobContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

func speechUsage(format string, args ...any) *exitError {
	return &exitError{code: 2, msg: fmt.Sprintf(format, args...)}
}

func speechSettings(cmd *cobra.Command, web bool) (*config.ResolvedConfig, error) {
	if err := checkCandidateSubmission(); err != nil {
		return nil, err
	}
	cfg := resolvedCfg
	auth := jobAuthError(cfg)
	if cfg != nil && (!web || auth == nil) {
		applyOutputFlags(cmd, cfg, speakOutputDir, speakTimeout)
		// Web omits speed unless explicitly supplied, preserving account preferences.
		cfg.SpeedDefaulted = cfg.SpeedDefaulted && !web && !cmd.Flags().Changed("speed")
	}
	if !web && cfg != nil {
		changed := cmd.Flags().Changed
		if changed("voice") {
			cfg.Voice = speakVoice
		}
		if changed("language") {
			cfg.Language = speakLanguage
		}
		if changed("speed") {
			cfg.Speed = speakSpeed
		}
	}
	if auth != nil {
		return nil, auth
	}
	return cfg, nil
}

func runSpeak(cmd *cobra.Command, args []string) error {
	resolved, err := speechSettings(cmd, false)
	if err != nil {
		return err
	}
	text, inputFile, fromStdin, err := readInput(args, speakFile)
	if err != nil {
		return err
	}

	strip := !speakRaw && inputFile != "" && isMarkdownFile(inputFile)
	options, err := speechOptions(cmd, strip)
	if err != nil {
		return err
	}
	if options.Enabled() && !utf8.ValidString(text) {
		return speechUsage("speech controls require valid UTF-8 input")
	}
	if strip {
		if options.Delivery != "" {
			text = markdown.StripNarration(text)
		} else {
			text = markdown.Strip(text)
		}
		stderrMsg("Preprocessed markdown from %s\n", filepath.Base(inputFile))
	}

	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return speechUsage("no text provided")
	}

	if count := units.UTF16Units(trimmed); count > 500_000 {
		return speechUsage("input exceeds 500,000 UTF-16 code units (%d units). Split into smaller chunks.", count)
	}

	voice, speed := resolved.Voice, resolved.Speed
	defaulted := resolved.VoiceDefaulted && !cmd.Flags().Changed("voice")
	if defaulted {
		voice = submissionDefaultVoice(resolved)
	}
	language := config.NormalizeLanguageCode(resolved.Language)
	if err := validateSpeechSpeed(speed); err != nil {
		return err
	}
	if language != "" && !config.IsValidLanguageCode(language) {
		return speechUsage("invalid language code: %s", language)
	}

	language = cmp.Or(language, config.DefaultLanguage)
	target := language
	changed := cmd.Flags().Changed
	explicit := changed("voice") && changed("language") && changed("speed")
	if wire := directSpeechPair(resolved, voice, language, speed); explicit && !options.Enabled() && wire != "" {
		voice = wire
	} else {
		voice, target, err = resolveSpeechVoice(cmd.Context(), resolved, voice, language, speed, defaulted, options)
		if err != nil {
			return err
		}
	}

	ctx, stop := jobContext()
	defer stop()
	req := api.SpeakRequest{SpeechOptions: options, Text: text, Voice: voice, Speed: resolved.Speed, Language: target}
	return submitSpeech(ctx, resolved, req, language, fromStdin)
}

func submitSpeech(ctx context.Context, cfg *config.ResolvedConfig, req api.SpeakRequest, language string, randomKey bool) error {
	web := req.Source == "webpage"
	key := speakIdempotencyKey
	// Omitted account preferences and pipes are not stable inputs for a replay.
	switch {
	case key == "" && randomKey:
		key = api.GenerateFromStdin()
	case key == "" && req.Enabled():
		var err error
		key, err = api.GenerateFromSpeech(req)
		if err != nil {
			return speechUsage("invalid speech options")
		}
	case key == "":
		text := req.Text
		if web {
			text = req.Webpage + "\n" + text
		}
		key = api.GenerateFromContent(text, req.Voice, req.Speed, language)
	}

	client := api.NewClientWithExecutionContext(cfg.APIURL, cfg.APIKey, Version, resolvedExecutionContext)
	label := "Submitting TTS request..."
	if web {
		label = "Submitting webpage TTS request..."
	}
	spin := speechSpinner(label)
	retry := submissionRetryConfig()
	retry.PreserveKey = retry.PreserveKey || req.Enabled() || os.Getenv("TTSBUDDY_REPLAY_ONLY") == "true"
	result := api.WithRetryResult(ctx, retry, func(k string) (*api.TTSResponse, int, error) {
		return client.Speak(ctx, req, k)
	}, key)
	spin.Stop()
	resp := result.Response
	if result.Err != nil {
		interrupted := ctx.Err() != nil
		if interrupted && !api.IsJobPersistenceFailure(resp) && !flagJSON {
			printStatus("\nInterrupted.\n")
		}
		failure := classifySubmissionFailure(result, interrupted, cfg.APIKey, "")
		if !web && failure.reason == "REQUEST_INTERRUPTED" {
			failure.action = submissionRetryAction()
		}
		return failure
	}
	if resp.JobID != "" {
		if err := config.SaveLastJob(resp.JobID); err != nil {
			stderrMsg("Warning: could not save job ID: %v\n", err)
		}
	}
	if web && resp.Status == "expired" {
		return classifyTerminalResponse(resp, "")
	}
	refresh := !web && speakIdempotencyKey == "" && !randomKey && !flagJSON && !speakNoDownload
	// The service validates the resolved voice and route. No client catalog copy.
	adaptive := !web && !req.Enabled() &&
		os.Getenv("TTSBUDDY_REPLAY_ONLY") != "true" && result.Status == http.StatusAccepted
	return handleSpeakResponse(ctx, client, resp, result.Status, cfg, refresh, adaptive)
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

func handleSpeakResponse(ctx context.Context, client *api.Client, resp *api.TTSResponse, status int, resolved *config.ResolvedConfig, refreshStaleLink, adaptive bool) error {
	finish := func(done *api.TTSResponse) error {
		return finishSpeak(ctx, client, done, resolved, refreshStaleLink)
	}
	switch resp.Status {
	case "completed":
		return finish(resp)
	case "expired":
		return cliError(1, "audio file has expired and been deleted. Submit a new request.", "AUDIO_EXPIRED", freshSubmission, false)
	case "failed":
		return classifyTerminalResponse(resp, "")
	}
	if status != 202 && resp.Status != "processing" {
		return unknownJobStatus(resp.JobID)
	}
	renderTranslationMeta(resp)
	window := pollWindow{adaptive: adaptive, v3: adaptive && resp.PollV3, observedTotal: resp.PollTotal}
	return pollUntilComplete(ctx, client, resp.JobID, resp.RetryAfterSeconds, resolved, finish, statusAction, window)
}

func pollUntilComplete(ctx context.Context, client *api.Client, jobID string, initialDelay *int, resolved *config.ResolvedConfig, onCompleted func(*api.TTSResponse) error, recoveryAction func(string) *api.CLIAction, window pollWindow) error {
	spin := speechSpinner("Queued job " + jobID[:min(len(jobID), 8)] + "...")
	defer spin.Stop()
	timeout, err := time.ParseDuration(resolved.PollTimeout)
	if err != nil {
		return invalidJobTimeout(resolved.PollTimeout).withJobAction(recoveryAction(jobID))
	}
	return pollJob(ctx, client, jobID, resolved, timeout, initialDelay, spin, onCompleted, recoveryAction, window)
}

func invalidJobTimeout(value string) *exitError {
	msg := fmt.Sprintf("invalid timeout value: %s (use Go duration syntax like 30s, 2m, 10m)", value)
	return cliError(2, msg, "INVALID_TIMEOUT", "Use Go duration syntax such as 30s, 2m, or 10m.", false)
}

// A watch reads metadata immediately. A submission or download waits for the service's first delay.
func pollJob(ctx context.Context, client *api.Client, id string, cfg *config.ResolvedConfig, timeout time.Duration,
	hint *int, spin *display.Spinner, complete func(*api.TTSResponse) error, action func(string) *api.CLIAction, window pollWindow) error {
	watch := spin == nil
	get := client.GetStatus
	resume := "Resume with: ttsbuddy status " + id
	message := "polling timed out after " + cfg.PollTimeout
	var delay time.Duration
	if watch {
		get = client.GetStatusMetadata
		resume += " --watch"
	} else {
		message += ". " + resume
		delay, hint = nextPollDelay(0, hint)
	}
	start := time.Now()
	deadline := start.Add(timeout)
	for (watch && delay != 0) || !time.Now().After(deadline) {
		if delay != 0 {
			if e := pollDelayDeadlineError(id, deadline, delay, hint); e != nil {
				return e.withJobAction(action(id))
			}
			select {
			case <-ctx.Done():
				if !flagJSON {
					printStatus("\nInterrupted. %s\n", resume)
				}
				return cliError(130, "interrupted while polling job "+id, "POLL_INTERRUPTED", resume, true).withJobAction(action(id))
			case <-time.After(delay):
			}
			if !time.Now().Before(deadline) {
				break
			}
		}
		request := get
		if (window.adaptive || window.recoverRendering) && !watch {
			request = client.GetSpeakStatus
			if window.v3 {
				request = client.GetAdaptiveStatus
			}
		}
		sent := time.Now()
		resp, status, err := request(ctx, id)
		window.roundTrip = time.Since(sent)
		switch {
		case err != nil:
			if e := jobProtocolError(err, id, action); e != nil {
				return e
			}
			if isPermanentError(err, status) {
				if watch {
					return handleStatusErrorWithCredential(err, id, cfg.APIKey)
				}
				e := classifyAPIErrorWithCredential(err, status, "", cfg.APIKey)
				if status == 401 || status == 403 {
					if e.details == nil {
						e.details = map[string]any{}
					}
					e.details["job_id"] = id
				}
				return e
			}
			stderrMsg("Status check failed (HTTP %d), retrying...\n", status)
		case resp.Status == "processing":
			msg := renderProgress(resp, time.Since(start))
			if watch {
				stderrMsg("%s elapsed\n", msg)
			} else {
				spin.Update(msg)
			}
		case resp.Status == "completed":
			return complete(resp)
		case resp.Status == "failed", resp.Status == "expired":
			if watch {
				return complete(resp)
			}
			if resp.Status == "failed" {
				return jobFailure(resp, id)
			}
			return cliError(1, "job "+id+": audio file has expired. Submit a new request.", "AUDIO_EXPIRED", freshSubmission, false).withJobAction(submissionRetryAction())
		case watch:
			return &exitError{code: 1, msg: unexpectedJob + id}
		default:
			return unknownJobStatus(id).withJobAction(action(id))
		}
		delay, hint = window.next(delay, resp)
	}
	return cliError(1, message, "POLL_TIMEOUT", resume, true).withJobAction(action(id))
}

func (e *exitError) withJobAction(action *api.CLIAction) *exitError {
	e.action = action
	return e
}

func jobFailure(resp *api.TTSResponse, id string) *exitError {
	e := classifyTerminalResponse(resp, id)
	if e.action == nil {
		e.action = submissionRetryAction()
	}
	return e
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
		delay = minDuration(min(previous, capDelay)*3/2, capDelay)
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
	if delay < time.Until(deadline) {
		return nil
	}
	next := "Resume with: ttsbuddy status " + jobID
	message := "polling timed out before the next status check for job " + jobID + "; " + next
	retrySeconds := 0
	if retryAfter != nil {
		retrySeconds = max(0, *retryAfter)
	}
	return structuredExitError(1, message, "CLI_ERROR", "POLL_TIMEOUT", next, true, retrySeconds)
}

func handleCompleted(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig) error {
	// Validate audio_url BEFORE emitting JSON — ensures --json never returns
	// exit 0 with an unusable payload. Execute() handles JSON error output.
	switch err := validateCompletedAudioURL(resp, resolved); {
	case err != nil:
		return err
	case api.CandidateAudioEnabled() && (speakNoDownload || speakOutput == ""):
		return renderStatus(resp, resp.JobID, resolved)
	// Bare --json mode keeps the response shape and does not download.
	// An explicit output path opts into download metadata below.
	case flagJSON && speakOutput == "":
		return display.PrintJSON(publicJob(resp))

	case speakNoDownload:
		printStatus("%s\n", resp.AudioURL)
		renderTranslationMeta(resp)
		renderCompletionSummary(resp, 0)
		return nil
	}

	return saveSpeechAudio(ctx, client, resp, resolved, resp.JobID, speakOutput, false)
}

// A failed transfer does not mean synthesis failed. An expired signed URL
// may be refreshed once for the accepted job. Never submit another job here.
func finishSpeak(ctx context.Context, client *api.Client, resp *api.TTSResponse, resolved *config.ResolvedConfig, refreshStaleLink bool) error {
	err := handleCompleted(ctx, client, resp, resolved)
	var status *api.DownloadStatusError
	if refreshStaleLink && ctx.Err() == nil && errors.As(err, &status) {
		switch status.StatusCode {
		case 400, 403, 404:
			fresh, _, readErr := client.GetStatus(ctx, resp.JobID)
			if readErr == nil && fresh.Status == "completed" && fresh.AudioURL != "" && fresh.AudioURL != resp.AudioURL {
				err = handleCompleted(ctx, client, fresh, resolved)
			}
		}
	}
	printDownloadFailure(err)
	return err
}

func printDownloadFailure(err error) {
	var dl *downloadFailure
	if !errors.As(err, &dl) || dl.audioURL == "" {
		return
	}
	printStatus("Download failed: %s\nAudio URL: %s\n", redactDownloadErrorForDisplay(dl.err, dl.audioURL), redactURLForDisplay(dl.audioURL))
}

func redactURLForDisplay(rawURL string) string {
	u, err := urlPkg.Parse(rawURL)
	if err != nil {
		return "(invalid URL)"
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}

func redactDownloadErrorForDisplay(err error, audioURL string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	redacted := redactURLForDisplay(audioURL)
	for _, sensitive := range sensitiveURLVariants(audioURL) {
		if sensitive != "" {
			msg = strings.ReplaceAll(msg, sensitive, redacted)
		}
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
	noFragment := *u
	noFragment.Fragment = ""
	for _, v := range []string{noFragment.String(), u.Redacted()} {
		if v != rawURL {
			variants = append(variants, v)
		}
	}
	if v := noFragment.Redacted(); v != rawURL && v != noFragment.String() {
		variants = append(variants, v)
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
	url := resp.AudioURL
	if api.CandidateAudioEnabled() {
		if api.ValidateCandidateAudio(url, resp.JobID) != nil {
			return &exitError{code: 1, msg: "invalid candidate delivery ticket"}
		}
	} else if url == "" {
		return &exitError{code: 1, msg: "completed but no audio URL in response"}
	} else if err := api.ValidateDownloadURL(url, apiHostFromURL(resolved.APIURL)); err != nil {
		msg := err.Error()
		if strings.HasPrefix(msg, "invalid download URL:") {
			msg = "invalid audio URL in API response"
		}
		return &exitError{code: 1, msg: msg}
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
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
		_, err = api.CopyBounded(os.Stdout, resp.Body, 500*1024*1024)
	}
	if err != nil && ctx.Err() != nil {
		if !flagJSON {
			printStatus("\nInterrupted.\n")
		}
		return cliError(130, "interrupted while downloading audio", "DOWNLOAD_INTERRUPTED", "Retry the same request.", true)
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

func readInput(args []string, path string) (string, string, bool, error) {
	if len(args) > 0 {
		if path != "" {
			return "", "", false, speechUsage("only one input source allowed (text argument, -f file, or stdin -)")
		}
		if args[0] != "-" {
			return args[0], "", false, nil
		}
	}
	if path == "" {
		if len(args) == 0 {
			if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
				return "", "", false, speechUsage("no input provided. Use: ttsbuddy speak \"text\", speak -f <file>, or pipe input")
			}
		}
		text, err := readBounded(os.Stdin)
		return text, "", true, err
	}
	// Stat the open file to avoid racing a path replacement.
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return "", "", false, speechUsage("file not found: %s", path)
	}
	var info os.FileInfo
	if err == nil {
		defer func() { _ = f.Close() }()
		info, err = f.Stat()
	}
	if err != nil {
		return "", "", false, &exitError{code: 1, msg: "reading file: " + err.Error()}
	}
	if !info.Mode().IsRegular() {
		return "", "", false, speechUsage("not a regular file: %s", path)
	}
	text, err := readBounded(f)
	if err != nil {
		path = ""
	}
	return text, path, false, err
}

// readBounded reads from r up to maxInputSize, returning an error if exceeded.
func readBounded(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxInputSize+1))
	if err != nil {
		return "", &exitError{code: 1, msg: "reading input: " + err.Error()}
	}
	if len(data) > maxInputSize {
		return "", speechUsage("input too large. The limit is 500,000 characters — split into smaller chunks.")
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
		return cliError(1, "TTS generation failed", "SERVICE_ERROR", retrySameRequest+".", true)
	}
	if api.IsJobPersistenceFailure(resp) {
		return classifyJobPersistenceFailure(resp)
	}
	var e *exitError
	const retry = "Submit again with a fresh idempotency key after checking the request."
	switch {
	case resp.Status == "expired":
		e = cliError(1, "audio file has expired. Submit a new request.", "AUDIO_EXPIRED", freshSubmission, false)
	case resp.Error == nil:
		e = cliError(1, "TTS generation failed", "SERVICE_ERROR", retry, false)
	default:
		e = classifyAPIError(&api.APIResponseError{StatusCode: 200, Response: *resp}, 200)
		e.retryable, e.nextAction = false, retry
		if api.NeedsNewIdempotencyKey(resp.Error) {
			e.nextAction = "Submit again with a fresh idempotency key (for example: --idempotency-key <new-value>)."
		}
	}
	if jobID != "" {
		e.msg = "Job " + jobID + ": " + e.msg
	}
	return e
}

func stderrMsg(format string, a ...any) {
	if !flagJSON && !flagQuiet {
		printStatus(format, a...)
	}
}

// isPermanentError returns true if the HTTP status indicates a non-retryable error.
// Covers auth (401), forbidden (403), not found (404), and bad request (400).
func isPermanentError(err error, httpStatus int) bool {
	return httpStatus == 400 || httpStatus == 401 || httpStatus == 403 || httpStatus == 404
}

func minDuration(a, b time.Duration) time.Duration { return min(a, b) }
