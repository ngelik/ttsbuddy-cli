package config

import (
	"cmp"
	"fmt"
	"os"
	"strconv"
	"time"
)

// FlagValues carries values from cobra flags. Pointer fields distinguish "not set" from zero.
type FlagValues struct {
	APIKey    *string
	Voice     *string
	Language  *string
	Speed     *float64
	OutputDir *string
	Timeout   *string
}

// ResolvedConfig contains fully resolved values with all defaults applied.
type ResolvedConfig struct {
	APIKey              string
	APIURL              string
	CLIAuthURL          string
	ClerkFrontendAPIURL string
	TTSAPIBaseURL       string
	AllowCustomAPIURL   bool
	Voice               string
	VoiceDefaulted      bool `json:"-"`
	Language            string
	Speed               float64
	SpeedDefaulted      bool `json:"-"`
	OutputDir           string
	PollTimeout         string
	CLISessionExpired   bool
}

// Resolve applies flags over environment, stored values and defaults. Callers control warning display.
func Resolve(cfg *Config, flags FlagValues) (*ResolvedConfig, []string) {
	var warnings []string
	r := &ResolvedConfig{
		APIKey:              cfg.APIKey,
		APIURL:              or(cfg.APIURL, DefaultAPIURL),
		CLIAuthURL:          or(cfg.CLIAuthURL, DefaultCLIAuthURL),
		ClerkFrontendAPIURL: DefaultClerkFAPIURL,
		TTSAPIBaseURL:       or(cfg.TTSAPIBaseURL, DefaultTTSAPIBaseURL),
		AllowCustomAPIURL:   cfg.AllowCustomAPIURL,
		Voice:               cfg.DefaultVoice,
		Language:            or(cfg.DefaultLanguage, DefaultLanguage),
		Speed:               orFloat(cfg.DefaultSpeed, DefaultSpeed),
		SpeedDefaulted:      cfg.DefaultSpeed == 0 && flags.Speed == nil,
		OutputDir:           or(cfg.OutputDir, DefaultOutputDir),
		PollTimeout:         or(cfg.PollTimeout, DefaultPollTimeout),
	}
	if r.APIKey != "" && !IsExternalCredential(r.APIKey) {
		r.APIKey = ""
		warnings = append(warnings, "stored API key is malformed; ignoring it")
	}
	if session, warning := ActiveCLISession(cfg, time.Now()); session != nil {
		r.APIKey = session.Credential
	} else if warning != "" {
		r.CLISessionExpired = warning == expiredWarning
		warnings = append(warnings, warning)
	}

	warnings = append(warnings, applyEnv(r)...)

	applyFlags(r, flags)
	if r.Voice == "" && flags.Voice == nil {
		r.VoiceDefaulted = true
		r.Voice = DefaultVoiceForLanguage(r.Language)
	}

	return r, warnings
}

func applyEnv(r *ResolvedConfig) []string {
	var warnings []string
	env := func(key string) string { return os.Getenv("TTSBUDDY_" + key) }
	fallback := func(key, value string, current any) {
		warnings = append(warnings, fmt.Sprintf("invalid TTSBUDDY_%s=%q, using default %v", key, value, current))
	}
	if v := env("ALLOW_CUSTOM_API_URL"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			r.AllowCustomAPIURL = b
		} else {
			fallback("ALLOW_CUSTOM_API_URL", v, r.AllowCustomAPIURL)
		}
	}
	if v := env("API_KEY"); v != "" {
		if IsExternalCredential(v) {
			r.APIKey = v
		} else {
			warnings = append(warnings, "invalid TTSBUDDY_API_KEY; ignoring it")
		}
	}
	r.APIURL = or(env("API_URL"), r.APIURL)
	r.CLIAuthURL = or(env("CLI_AUTH_URL"), r.CLIAuthURL)
	if v := env("CLERK_FRONTEND_API_URL"); v != "" {
		if r.AllowCustomAPIURL || env("ALLOW_CUSTOM_API_URL") == "true" {
			r.ClerkFrontendAPIURL = v
		} else {
			warnings = append(warnings, "ignoring TTSBUDDY_CLERK_FRONTEND_API_URL without custom API URL opt-in")
		}
	}
	r.TTSAPIBaseURL = or(env("TTS_API_BASE_URL"), r.TTSAPIBaseURL)
	r.Voice = or(env("VOICE"), r.Voice)
	if v := env("LANGUAGE"); v != "" {
		if IsValidLanguageCode(v) {
			r.Language = v
		} else {
			fallback("LANGUAGE", v, r.Language)
		}
	}
	if v := env("SPEED"); v != "" {
		if speed, err := strconv.ParseFloat(v, 64); err == nil {
			r.Speed = speed
			r.SpeedDefaulted = false
		} else {
			fallback("SPEED", v, fmt.Sprintf("%.1f", r.Speed))
		}
	}
	r.OutputDir = or(env("OUTPUT_DIR"), r.OutputDir)
	if v := env("TIMEOUT"); v != "" {
		if _, err := time.ParseDuration(v); err == nil {
			r.PollTimeout = v
		} else {
			fallback("TIMEOUT", v, r.PollTimeout)
		}
	}
	return warnings
}

func applyFlags(r *ResolvedConfig, f FlagValues) {
	setFlag(&r.APIKey, f.APIKey)
	setFlag(&r.Voice, f.Voice)
	setFlag(&r.Language, f.Language)
	setFlag(&r.Speed, f.Speed)
	setFlag(&r.OutputDir, f.OutputDir)
	setFlag(&r.PollTimeout, f.Timeout)
}

func setFlag[T any](dest, flag *T) {
	if flag != nil {
		*dest = *flag
	}
}

func or(val, fallback string) string { return cmp.Or(val, fallback) }

func orFloat(val, fallback float64) float64 { return cmp.Or(val, fallback) }

func DefaultVoiceForLanguage(language string) string {
	switch NormalizeLanguageCode(language) {
	case "ru":
		return "ru_m"
	case "", "en", "en-us":
		return DefaultVoice
	case "en-gb":
		return "voice:en-gb-emma"
	default:
		return ""
	}
}
