package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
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
	OutputDir           string
	PollTimeout         string
	CLISessionExpired   bool
}

// Resolve applies precedence: flags > env vars > config file > defaults.
// Returns the resolved config and any warnings (e.g., invalid env var values).
// Callers should decide whether to print warnings based on output mode.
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
		OutputDir:           or(cfg.OutputDir, DefaultOutputDir),
		PollTimeout:         or(cfg.PollTimeout, DefaultPollTimeout),
	}
	if r.APIKey != "" && !IsExternalCredential(r.APIKey) {
		r.APIKey = ""
		warnings = append(warnings, "stored API key is malformed; ignoring it")
	}
	now := time.Now()
	r.CLISessionExpired = IsCLISessionExpired(cfg, now)
	if session, warning := ActiveCLISession(cfg, now); session != nil {
		r.APIKey = session.Credential
	} else if warning != "" {
		warnings = append(warnings, warning)
	}

	// Layer 2: environment variables override config file.
	warnings = append(warnings, applyEnv(r)...)

	// Layer 3: flags override everything.
	applyFlags(r, flags)
	if r.Voice == "" && flags.Voice == nil {
		r.VoiceDefaulted = true
		r.Voice = DefaultVoiceForLanguage(r.Language)
	}

	return r, warnings
}

func applyEnv(r *ResolvedConfig) []string {
	var warnings []string
	if v := os.Getenv("TTSBUDDY_ALLOW_CUSTOM_API_URL"); v != "" {
		allow, err := strconv.ParseBool(v)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid TTSBUDDY_ALLOW_CUSTOM_API_URL=%q, using default %v", v, r.AllowCustomAPIURL))
		} else {
			r.AllowCustomAPIURL = allow
		}
	}
	if v := os.Getenv("TTSBUDDY_API_KEY"); v != "" {
		if IsExternalCredential(v) {
			r.APIKey = v
		} else {
			warnings = append(warnings, "invalid TTSBUDDY_API_KEY; ignoring it")
		}
	}
	if v := os.Getenv("TTSBUDDY_API_URL"); v != "" {
		r.APIURL = v
	}
	if v := os.Getenv("TTSBUDDY_CLI_AUTH_URL"); v != "" {
		r.CLIAuthURL = v
	}
	if v := os.Getenv("TTSBUDDY_CLERK_FRONTEND_API_URL"); v != "" {
		if r.AllowCustomAPIURL || os.Getenv("TTSBUDDY_ALLOW_CUSTOM_API_URL") == "true" {
			r.ClerkFrontendAPIURL = v
		} else {
			warnings = append(warnings, "ignoring TTSBUDDY_CLERK_FRONTEND_API_URL without custom API URL opt-in")
		}
	}
	if v := os.Getenv("TTSBUDDY_TTS_API_BASE_URL"); v != "" {
		r.TTSAPIBaseURL = v
	}
	if v := os.Getenv("TTSBUDDY_VOICE"); v != "" {
		r.Voice = v
	}
	if v := os.Getenv("TTSBUDDY_LANGUAGE"); v != "" {
		if IsValidLanguageCode(v) {
			r.Language = v
		} else {
			warnings = append(warnings, fmt.Sprintf("invalid TTSBUDDY_LANGUAGE=%q, using default %s", v, r.Language))
		}
	}
	if v := os.Getenv("TTSBUDDY_SPEED"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid TTSBUDDY_SPEED=%q, using default %.1f", v, r.Speed))
		} else {
			r.Speed = f
		}
	}
	if v := os.Getenv("TTSBUDDY_OUTPUT_DIR"); v != "" {
		r.OutputDir = v
	}
	if v := os.Getenv("TTSBUDDY_TIMEOUT"); v != "" {
		if _, err := time.ParseDuration(v); err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid TTSBUDDY_TIMEOUT=%q, using default %s", v, r.PollTimeout))
		} else {
			r.PollTimeout = v
		}
	}
	return warnings
}

func applyFlags(r *ResolvedConfig, f FlagValues) {
	if f.APIKey != nil {
		r.APIKey = *f.APIKey
	}
	if f.Voice != nil {
		r.Voice = *f.Voice
	}
	if f.Language != nil {
		r.Language = *f.Language
	}
	if f.Speed != nil {
		r.Speed = *f.Speed
	}
	if f.OutputDir != nil {
		r.OutputDir = *f.OutputDir
	}
	if f.Timeout != nil {
		r.PollTimeout = *f.Timeout
	}
}

func or(val, fallback string) string {
	if val != "" {
		return val
	}
	return fallback
}

func orFloat(val, fallback float64) float64 {
	if val != 0 {
		return val
	}
	return fallback
}

func DefaultVoiceForLanguage(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	switch language {
	case "", "en", "en-us":
		return DefaultVoice
	case "en-gb":
		return "nano:bf_emma"
	default:
		return "st_m1"
	}
}
