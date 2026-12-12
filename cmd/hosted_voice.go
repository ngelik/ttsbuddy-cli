package cmd

import (
	"context"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

var liveCatalog = func(ctx context.Context, base string) (*api.HostedCatalog, error) {
	return api.NewClient("", "", Version).FetchHostedCatalog(ctx, base)
}

var liveEnglishMode = func(ctx context.Context, base string) (api.EnglishMode, error) {
	catalog, err := liveCatalog(ctx, base)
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
	if !isRecordedDemo(settings) && !isEnglishLanguage(language) && (defaulted || voice == api.PhononDefault) {
		// The omission is part of request identity. A replay after a routing change
		// must submit the original intent instead of pinning a newly preferred model.
		catalog, err := liveCatalog(ctx, settings.TTSAPIBaseURL)
		if err != nil {
			return "", "", catalogDefaultsError()
		}
		if defaulted && api.IsRetainedLanguageCode(language) {
			// Before the extension, the Edge service applied an account's saved
			// voice to omitted requests. Keep the legacy speaker for that deployment.
			if catalog.LanguageDefaults == nil {
				return voice, language, nil
			}
			return "", language, nil
		}
		deployed, enrolled := catalog.LanguageDefaults[language]
		if !enrolled {
			return "", "", unavailableVoiceError()
		}
		if speed != 0 && (speed < *deployed.MinSpeed || speed > *deployed.MaxSpeed) {
			return "", "", &exitError{code: 2, msg: "selected speed is outside the advertised range for this voice"}
		}
		if defaulted {
			return "", language, nil
		}
		return deployed.ID, language, nil
	}
	language = api.CanonicalRetainedLanguageCode(voice, language)
	if !validSubmissionVoice(settings, voice, language, speed) {
		return "", "", unavailableVoiceError()
	}
	return voice, language, nil
}

func languageDefaultForSubmission(ctx context.Context, base, lang string) (*api.Voice, error) {
	catalog, err := liveCatalog(ctx, base)
	if err != nil {
		return nil, catalogDefaultsError()
	}
	deployed, ok := catalog.LanguageDefaults[lang]
	if !ok {
		return nil, nil
	}
	return &deployed, nil
}

func catalogDefaultsError() error {
	return structuredExitError(1, "could not verify the deployed language defaults", "CLI_ERROR", "CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all before submitting.", true, 0)
}

func unavailableVoiceError() error {
	return &exitError{code: 2, msg: "selected voice and language are no longer available; choose a voice-language pair from `ttsbuddy voices --all`"}
}
