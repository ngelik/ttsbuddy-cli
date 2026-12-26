package cmd

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/webpage"
	"github.com/spf13/cobra"
)

var fetchArticleForWeb = webpage.FetchArticle

var webCmd = &cobra.Command{
	Use:   "web <url>",
	Short: "Convert a webpage to speech",
	Long: `Fetch a webpage, extract readable article text, and convert it to speech.

When --voice, --language, or --speed are omitted, your TTSBuddy account
preferences apply before audio generation.`,
	Args:         exactArgs(1),
	SilenceUsage: true,
	PreRunE:      checkSpeechOutput,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runWeb(cmd, args[0])
	},
}

func init() {
	speechFlags(webCmd, "voice ID (account preference when omitted)",
		"target language code (account preference when omitted)", "speed 0.5-1.5 (account preference when omitted)")
}

func runWeb(cmd *cobra.Command, rawURL string) error {
	resolved, err := speechSettings(cmd, true)
	if err != nil {
		return err
	}
	changed := cmd.Flags().Changed
	req := api.SpeakRequest{Source: "webpage", Translate: "auto"}

	ctx := cmd.Context()
	if changed("voice") {
		req.Voice = strings.TrimSpace(speakVoice)
		if req.Voice == "" {
			return speechUsage("voice cannot be empty")
		}
	}
	if changed("language") {
		req.Language = config.NormalizeLanguageCode(speakLanguage)
		if !config.IsValidLanguageCode(req.Language) {
			return speechUsage("invalid language code: %s", speakLanguage)
		}

		if req.Voice == "" && !api.IsRetainedLanguageCode(req.Language) && !isEnglishLanguage(req.Language) {
			deployed, err := languageDefaultForSubmission(ctx, resolved.TTSAPIBaseURL, req.Language)
			if err != nil {
				return err
			}
			if deployed == nil {
				return speechUsage("selected language is no longer available; choose a supported language from ttsbuddy voices --all")
			}
		}
	}
	if changed("speed") {
		req.Speed = speakSpeed
		if (api.IsRussianVoice(api.CanonicalVoiceID(req.Voice)) || req.Language == "ru") && req.Speed < api.RussianSpeedMin {
			return russianSpeedError()
		}
		if err := validateSpeechSpeed(req.Speed); err != nil {
			return err
		}
	}
	if config.IsRetiredRussianVoice(req.Voice, req.Language) {
		return retiredRussianVoiceError()
	}
	identityLanguage := req.Language
	switch {
	case req.Language == "ru" || (req.Voice != "" && req.Language != ""):
		req.Voice, req.Language, err = resolveSubmissionVoice(ctx, resolved, req.Voice, req.Language, req.Speed, req.Voice == "")
	case req.Voice != "":
		req.Voice, err = resolveWebVoice(ctx, resolved, req.Voice)
	case !isRecordedDemo(resolved) && isEnglishLanguage(req.Language):
		var mode api.EnglishMode
		mode, err = englishModeForSubmission(ctx, resolved)
		if err == nil && mode == api.EnglishLegacy && req.Language == "en-gb" {
			return unavailableVoiceError()
		}
	}
	if err != nil {
		return err
	}

	ctx, stop := jobContext()
	defer stop()
	spin := speechSpinner("Fetching webpage...")
	article, err := fetchArticleForWeb(ctx, rawURL, Version)
	spin.Stop()
	if err == nil {
		title := cmp.Or(strings.TrimSpace(article.Title), article.URL)
		stderrMsg("Extracted %q (%d chars)\n", title, utf8.RuneCountInString(article.Text))
		err = webpage.ValidateText(article.Text)
	}
	if err != nil {
		return &exitError{code: 2, msg: err.Error()}
	}
	req.Text, req.Webpage, req.SourceTitle = article.Text, article.URL, article.Title

	return submitSpeech(ctx, resolved, req, identityLanguage, !changed("voice") || !changed("language") || !changed("speed"))
}
