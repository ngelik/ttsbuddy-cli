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

// Validate the original input before normalizing it for display. A familiar
// speaker suffix alone does not authorize an arbitrary catalog prefix.
func catalogPublicVoiceID(catalog *api.HostedCatalog, selected string) string {
	if catalog == nil {
		return ""
	}
	if api.IsEnglishVoice(selected) && catalog.SubmissionVoiceID(selected) == "" {
		return ""
	}
	return api.CanonicalVoiceID(selected)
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

func russianSpeedError() error {
	return &exitError{code: 2, msg: "speed for ru_m and ru_f must be between 0.8 and 1.5"}
}

func resolveSubmissionVoice(ctx context.Context, settings *config.ResolvedConfig, voice, language string, speed float64, defaulted bool) (string, string, error) {
	language = config.NormalizeLanguageCode(language)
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
			if catalog.English != api.EnglishNamed {
				return "", "", unavailableVoiceError()
			}
			publicID := catalogPublicVoiceID(catalog, voice)
			rawID := catalog.SubmissionVoiceID(publicID)
			if rawID == "" || publicID == "" || !catalogContainsPair(catalog, publicID, language) {
				return "", "", unavailableVoiceError()
			}
			return rawID, "en", nil
		}
		selected := api.CanonicalVoiceID(voice)
		if defaulted {
			selected = catalog.LanguageDefaults[language].ID
		}
		if api.IsRussianVoice(selected) && speed != 0 && (speed < api.RussianSpeedMin || speed > api.AcceptedSpeedMax) {
			return "", "", russianSpeedError()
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
		publicID := catalogPublicVoiceID(catalog, voice)
		rawID := catalog.SubmissionVoiceID(publicID)
		if rawID == "" || publicID == "" || !catalogContainsPair(catalog, publicID, language) {
			return "", "", unavailableVoiceError()
		}
		language = api.CanonicalRetainedLanguageCode(publicID, language)
		return rawID, language, nil
	}
	language = api.CanonicalRetainedLanguageCode(voice, language)
	if !validSubmissionVoice(settings, voice, language, speed) {
		return "", "", unavailableVoiceError()
	}
	return voice, language, nil
}

func resolveWebVoice(ctx context.Context, settings *config.ResolvedConfig, voice string) (string, error) {
	catalog, err := liveCatalog(ctx, settings.TTSAPIBaseURL)
	if err != nil {
		if api.IsEnglishVoice(voice) {
			return "", structuredExitError(1, "could not verify the deployed English voice catalog", "CLI_ERROR", "CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all before submitting.", true, 0)
		}
		return "", catalogDefaultsError()
	}
	if catalog.English == api.EnglishPaused && api.IsEnglishVoice(voice) {
		return "", structuredExitError(1, "English synthesis is temporarily paused", "CLI_ERROR", "ENGLISH_PAUSED", "Retry when English synthesis is available.", true, 0)
	}
	publicID := catalogPublicVoiceID(catalog, voice)
	if publicID == "" {
		return "", unavailableVoiceError()
	}
	rawID := catalog.SubmissionVoiceID(publicID)
	if rawID == "" {
		return "", unavailableVoiceError()
	}
	if api.IsEnglishVoice(publicID) && catalog.English != api.EnglishNamed {
		return "", unavailableVoiceError()
	}
	if !catalogContainsVoice(catalog, publicID) {
		return "", unavailableVoiceError()
	}
	return rawID, nil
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
	if voice == "" {
		return false
	}
	requested := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(language, "_", "-")))
	base, regional := requested, false
	if index := strings.IndexByte(requested, '-'); index >= 0 {
		base, regional = requested[:index], true
	}
	for _, candidate := range catalog.Voices {
		if candidate.ID != voice || candidate.LanguageCode != base {
			continue
		}
		if !regional || candidate.LocaleCode == requested ||
			(strings.HasPrefix(candidate.ID, "st_") && candidate.LocaleCode == base) {
			return true
		}
	}
	return false
}

func catalogContainsVoice(catalog *api.HostedCatalog, voice string) bool {
	if catalog == nil {
		return false
	}
	if voice == "" {
		return false
	}
	for _, candidate := range catalog.Voices {
		if candidate.ID == voice {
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
