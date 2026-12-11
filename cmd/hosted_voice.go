package cmd

import (
	"context"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

var liveEnglishMode = func(ctx context.Context, base string) (api.EnglishMode, error) {
	catalog, err := api.NewClient("", "", Version).FetchHostedCatalog(ctx, base)
	if err != nil {
		return "", err
	}
	return catalog.English, nil
}

func isEnglishLanguage(language string) bool {
	return language == "en" || language == "en-us" || language == "en-gb"
}

func englishModeForSubmission(ctx context.Context, settings *config.ResolvedConfig) (api.EnglishMode, error) {
	mode, err := liveEnglishMode(ctx, settings.TTSAPIBaseURL)
	if err != nil {
		return "", structuredExitError(1, "could not verify the deployed English voice catalog", "CLI_ERROR", "CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all before submitting.", true, 0)
	}
	if mode == api.EnglishPaused {
		return "", structuredExitError(1, "English synthesis is temporarily paused", "CLI_ERROR", "ENGLISH_PAUSED", "Retry when English synthesis is available.", true, 0)
	}
	return mode, nil
}

func resolveSubmissionVoice(ctx context.Context, settings *config.ResolvedConfig, voice, language string, speed float64, defaulted bool) (string, string, error) {
	if isEnglishLanguage(language) && !isRecordedDemo(settings) {
		mode, err := englishModeForSubmission(ctx, settings)
		if err != nil {
			return "", "", err
		}
		if mode == api.EnglishSupertonic {
			if defaulted {
				voice = "st_m1"
			}
			if strings.HasPrefix(api.CanonicalVoiceID(voice), "st_") && (language == "en" || language == "en-us") {
				return voice, "en", nil
			}
			return "", "", unavailableVoiceError()
		}
	}
	language = api.CanonicalRetainedLanguageCode(voice, language)
	if !validSubmissionVoice(settings, voice, language, speed) {
		return "", "", unavailableVoiceError()
	}
	return voice, language, nil
}

func unavailableVoiceError() error {
	return &exitError{code: 2, msg: "selected voice and language are no longer available; choose a voice-language pair from `ttsbuddy voices --all`"}
}
