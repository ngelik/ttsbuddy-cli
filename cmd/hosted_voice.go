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
	if !isRecordedDemo(settings) {
		catalog, err := liveCatalog(ctx, settings.TTSAPIBaseURL)
		if err != nil {
			if isEnglishLanguage(language) {
				return "", "", structuredExitError(1, "could not verify the deployed English voice catalog", "CLI_ERROR", "CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all before submitting.", true, 0)
			}
			return "", "", catalogDefaultsError()
		}
		if isEnglishLanguage(language) {
			if catalog.English == api.EnglishPaused {
				return "", "", structuredExitError(1, "English synthesis is temporarily paused", "CLI_ERROR", "ENGLISH_PAUSED", "Retry when English synthesis is available.", true, 0)
			}
			if catalog.English != api.EnglishNano {
				return "", "", unavailableVoiceError()
			}
			if !catalogContainsPair(catalog, voice, language) {
				return "", "", unavailableVoiceError()
			}
			return voice, "en", nil
		}
		if defaulted {
			// The omission is part of request identity. A replay after a routing change
			// must submit the original intent, but only while the live policy still
			// advertises a voice for this language or requested locale.
			if !catalogContainsLanguage(catalog, language) {
				return "", "", unavailableVoiceError()
			}
			return "", language, nil
		}
		if !catalogContainsPair(catalog, voice, language) {
			return "", "", unavailableVoiceError()
		}
		language = api.CanonicalRetainedLanguageCode(voice, language)
		return api.CanonicalVoiceID(voice), language, nil
	}
	language = api.CanonicalRetainedLanguageCode(voice, language)
	if !validSubmissionVoice(settings, voice, language, speed) {
		return "", "", unavailableVoiceError()
	}
	return voice, language, nil
}

func catalogContainsLanguage(catalog *api.HostedCatalog, language string) bool {
	if catalog == nil {
		return false
	}
	requested := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(language, "_", "-")))
	base, regional := requested, false
	if index := strings.IndexByte(requested, '-'); index >= 0 {
		base, regional = requested[:index], true
	}
	for _, candidate := range catalog.Voices {
		if candidate.LanguageCode != base {
			continue
		}
		if !regional || candidate.LocaleCode == requested ||
			(strings.HasPrefix(candidate.ID, "st_") && candidate.LocaleCode == base) {
			return true
		}
	}
	return false
}

func catalogContainsPair(catalog *api.HostedCatalog, voice, language string) bool {
	if catalog == nil {
		return false
	}
	id := api.CanonicalVoiceID(voice)
	if id == "" {
		return false
	}
	requested := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(language, "_", "-")))
	base, regional := requested, false
	if index := strings.IndexByte(requested, '-'); index >= 0 {
		base, regional = requested[:index], true
	}
	for _, candidate := range catalog.Voices {
		if candidate.ID != id || candidate.LanguageCode != base {
			continue
		}
		if !regional || candidate.LocaleCode == requested ||
			(strings.HasPrefix(candidate.ID, "st_") && candidate.LocaleCode == base) {
			return true
		}
	}
	return false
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
