package cmd

import (
	"context"
	"os"
	"slices"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

var liveCatalog = func(ctx context.Context, base string) (*api.HostedCatalog, error) {
	return api.NewClient("", "", Version).FetchHostedCatalog(ctx, base)
}

func isEnglishLanguage(language string) bool {
	return language == "en" || language == "en-us" || language == "en-gb"
}

// Validate the original input before normalizing it for display. A familiar
// speaker suffix alone does not authorize an arbitrary catalog prefix.
func catalogPublicVoiceID(catalog *api.HostedCatalog, selected string) string {
	return catalog.PublicSelection(selected)
}

func checkVoiceCatalog(mode api.EnglishMode, err error, english bool) error {
	if err != nil {
		if !english {
			return catalogDefaultsError()
		}
		return cliError(1, "could not verify the deployed English voice catalog",
			"CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all before submitting.", true)
	}
	if english && mode == api.EnglishPaused {
		return cliError(1, "English synthesis is temporarily paused",
			"ENGLISH_PAUSED", "Retry when English synthesis is available.", true)
	}
	return nil
}

func submissionCatalog(ctx context.Context, settings *config.ResolvedConfig, english bool) (*api.HostedCatalog, error) {
	catalog, err := liveCatalog(ctx, settings.TTSAPIBaseURL)
	var mode api.EnglishMode
	if catalog != nil {
		mode = catalog.English
	}
	return catalog, checkVoiceCatalog(mode, err, english)
}

func retiredRussianVoiceError() error {
	return cliError(2, config.RetiredRussianVoiceMessage, "VOICE_RETIRED", "Pass the selected ID with --voice.", false)
}

func russianUnavailableError() error {
	return cliError(1, "Russian speech is temporarily unavailable", "CATALOG_UNAVAILABLE", "Retry when Russian voices are available.", true)
}

func russianSpeedError() error {
	return &exitError{code: 2, msg: "speed for ru_m and ru_f must be between 0.8 and 1.5"}
}

// The bundled identities only tell us whether public and wire spellings
// coincide. The hosted API still verifies current availability and speed
// before reserving usage. Regional tags can have different legacy payloads.
// Keep slower requests on discovery because renderer speed floors differ.
func directSpeechPair(cfg *config.ResolvedConfig, voice, language string, speed float64) bool {
	if cfg.APIURL != config.DefaultAPIURL || cfg.TTSAPIBaseURL != config.DefaultTTSAPIBaseURL ||
		api.CandidateAudioEnabled() || os.Getenv("TTSBUDDY_FORCE_DISCOVERY") != "" ||
		language == "en" || strings.Contains(language, "-") ||
		!(speed >= 0.8 && speed <= api.AcceptedSpeedMax) {
		return false
	}
	return voice != "" && api.CanonicalVoiceID(voice) == voice && api.IsRetainedVoiceLanguagePair(voice, language)
}

func resolveSubmissionVoice(ctx context.Context, settings *config.ResolvedConfig, voice, language string,
	speed float64, defaulted bool) (string, string, error) {
	return resolveSpeechVoice(ctx, settings, voice, language, speed, defaulted, api.SpeechOptions{})
}

func resolveSpeechVoice(ctx context.Context, settings *config.ResolvedConfig, voice, language string,
	speed float64, defaulted bool, options api.SpeechOptions) (string, string, error) {
	language = config.NormalizeLanguageCode(language)
	if !defaulted && config.IsRetiredRussianVoice(voice, language) {
		return "", "", retiredRussianVoiceError()
	}
	if isRecordedDemo(settings) {
		if options.Enabled() {
			return "", "", speechUnavailable()
		}
		language = api.CanonicalRetainedLanguageCode(voice, language)
		if validSubmissionVoice(settings, voice, language, speed) {
			return voice, language, nil
		}
		return "", "", unavailableVoiceError()
	}
	english := isEnglishLanguage(language)
	catalog, err := submissionCatalog(ctx, settings, english)
	if err != nil {
		return "", "", err
	}
	if catalog.Revision != "" {
		if language == "ru" && catalog.LanguageDefaults["ru"].ID == "" {
			return "", "", russianUnavailableError()
		}
		choice, ok := catalog.DefaultForLanguage(language)
		if !defaulted {
			id := catalog.PublicSelection(voice)
			ok = false
			for _, row := range api.FilterVoices(catalog.Voices, language, "") {
				if row.ID == id {
					choice, ok = row, true
					break
				}
			}
		}
		if !ok {
			if defaulted {
				return "", "", unavailableLanguageError()
			}
			return "", "", unavailableVoiceError()
		}
		if err := validateHostedSpeed(choice, speed); err != nil {
			// Only replace the built-in default, never a user preference.
			if !settings.SpeedDefaulted {
				return "", "", err
			}
			settings.Speed = *choice.RecommendedSpeed
		}
		if err := checkControls(options, choice, settings.Speed, defaulted); err != nil {
			return "", "", err
		}
		if defaulted {
			return "", language, nil
		}
		if options.Enabled() {
			language = choice.LanguageCode
		}
		return catalog.SubmissionVoiceID(choice.ID), language, nil
	}
	if options.Enabled() {
		return "", "", speechUnavailable()
	}
	if english {
		if catalog.English != api.EnglishNamed {
			return "", "", unavailableVoiceError()
		}
	} else {
		if language == "ru" && catalog.LanguageDefaults["ru"].ID != "ru_m" {
			return "", "", russianUnavailableError()
		}
		selected := api.CanonicalVoiceID(voice)
		if defaulted {
			selected = catalog.LanguageDefaults[language].ID
		}
		if api.IsRussianVoice(selected) && speed != 0 && (speed < api.RussianSpeedMin || speed > api.AcceptedSpeedMax) {
			return "", "", russianSpeedError()
		}
		// Omission is part of the original request identity on replay.
		if defaulted {
			if catalogContainsLanguage(catalog, language) {
				return "", language, nil
			}
			return "", "", unavailableLanguageError()
		}
	}
	id := catalogPublicVoiceID(catalog, voice)
	wire := catalog.SubmissionVoiceID(id)
	if wire == "" || !catalogContainsPair(catalog, id, language) {
		return "", "", unavailableVoiceError()
	}
	if english {
		return wire, "en", nil
	}
	return wire, api.CanonicalRetainedLanguageCode(id, language), nil
}

func validateHostedSpeed(choice api.Voice, speed float64) error {
	if speed == 0 {
		return nil
	}
	if len(choice.Speeds) > 0 && !slices.Contains(choice.Speeds, speed) {
		return speechUsage("speed for %s must be one of %v", choice.ID, choice.Speeds)
	}
	if speed < *choice.MinSpeed || speed > *choice.MaxSpeed {
		return speechUsage("speed for %s must be between %g and %g", choice.ID, *choice.MinSpeed, *choice.MaxSpeed)
	}
	return nil
}

func resolveWebVoice(ctx context.Context, settings *config.ResolvedConfig, voice string, speed float64) (string, error) {
	catalog, err := submissionCatalog(ctx, settings, api.IsEnglishVoice(voice))
	if err != nil {
		return "", err
	}
	id := catalogPublicVoiceID(catalog, voice)
	wire := catalog.SubmissionVoiceID(id)
	if wire == "" || (api.IsEnglishVoice(id) && catalog.English != api.EnglishNamed) {
		return "", unavailableVoiceError()
	}
	// A style can span languages. Preserve the account's language preference
	// and reject only speeds unsupported by every matching row.
	err = unavailableVoiceError()
	for _, row := range catalog.Voices {
		if row.ID == id {
			if catalog.Revision == "" {
				return wire, nil
			}
			if err = validateHostedSpeed(row, speed); err == nil {
				return wire, nil
			}
		}
	}
	return "", err
}

func catalogContainsLanguage(catalog *api.HostedCatalog, language string) bool {
	return catalogMatches(catalog, "", language)
}

func catalogContainsPair(catalog *api.HostedCatalog, voice, language string) bool {
	return voice != "" && catalogMatches(catalog, voice, language)
}

func catalogMatches(catalog *api.HostedCatalog, voice, language string) bool {
	if catalog == nil {
		return false
	}
	locale := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(language)), "_", "-")
	base, _, regional := strings.Cut(locale, "-")
	for _, v := range catalog.Voices {
		if v.LanguageCode != base || (voice != "" && v.ID != voice) {
			continue
		}
		if !regional || v.LocaleCode == locale || (v.LocaleCode == base && strings.HasPrefix(v.ID, "st_")) {
			return true
		}
	}
	return false
}

func catalogDefaultsError() error {
	return cliError(1, "could not verify the deployed language defaults", "CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all before submitting.", true)
}

func unavailableLanguageError() error {
	return speechUsage("selected language is no longer available; choose a supported language from ttsbuddy voices --all")
}

func unavailableVoiceError() error {
	return &exitError{code: 2, msg: "selected voice and language are no longer available; choose a voice-language pair from `ttsbuddy voices --all`"}
}
