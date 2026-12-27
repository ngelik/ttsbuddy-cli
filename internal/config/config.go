package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ConfigDirEnv         = "TTSBUDDY_CONFIG_DIR"
	DefaultAPIURL        = "https://www.ttsbuddy.com/v1/agent-tts"
	DefaultTTSAPIBaseURL = "https://tts.api.prod.ttsbuddy.website"
	DefaultVoice         = "voice:en-us-heart"
	DefaultLanguage      = "en"
	DefaultSpeed         = 1.2
	DefaultOutputDir     = "."
	DefaultPollTimeout   = "10m"
	DefaultCLIAuthURL    = "https://www.ttsbuddy.com/v1/cli-auth"
	DefaultClerkFAPIURL  = "https://clerk.ttsbuddy.com"
)

// Config represents the persisted configuration file.
type Config struct {
	APIKey            string            `json:"api_key,omitempty"`
	CLISession        *StoredCLISession `json:"cli_session,omitempty"`
	CLIAuthURL        string            `json:"cli_auth_url,omitempty"`
	APIURL            string            `json:"api_url,omitempty"`
	TTSAPIBaseURL     string            `json:"tts_api_base_url,omitempty"`
	AllowCustomAPIURL bool              `json:"allow_custom_api_url,omitempty"`
	DefaultVoice      string            `json:"default_voice,omitempty"`
	DefaultLanguage   string            `json:"default_language,omitempty"`
	DefaultSpeed      float64           `json:"default_speed,omitempty"`
	OutputDir         string            `json:"output_dir,omitempty"`
	PollTimeout       string            `json:"poll_timeout,omitempty"`
}

type StoredCLISession struct {
	Credential string `json:"credential"`
	ExpiresAt  string `json:"expires_at"`
}

var configMutationMu sync.Mutex

var configDirOverride atomic.Pointer[string]

func IsValidKey(key string) bool {
	return key == "speed" || key == "allow_custom_api_url" || (&Config{}).stringField(key) != nil
}

var languagePattern = regexp.MustCompile(`^[a-z][a-z-]{0,6}[a-z]$`)

// NormalizeLanguageCode preserves regional distinctions except for Russian,
// whose public voices and request language use one base code.
func NormalizeLanguageCode(value string) string {
	value = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "_", "-")
	if value == "ru-ru" {
		return "ru"
	}
	return value
}

const RetiredRussianVoiceMessage = "Your previous Russian voice is no longer available. Choose a current voice from ttsbuddy voices --language ru."

// Recognize retired IDs and old selector keys without accepting these aliases
// as valid voices for other languages. URL decoding may have changed + to space.
var retiredRussianStyle = regexp.MustCompile(`(?i)^(?:st_)?[fm][1-5](?:_fast)?(?:[+ ]a|[+: ](ru(?:[-_]ru)?))?$`)

func IsRetiredRussianVoice(voice, language string) bool {
	matches := retiredRussianStyle.FindStringSubmatch(strings.TrimSpace(voice))
	return matches != nil && (matches[1] != "" || NormalizeLanguageCode(language) == "ru")
}

func IsValidLanguageCode(value string) bool {
	return languagePattern.MatchString(NormalizeLanguageCode(value))
}

// ValidationError represents a user input validation failure (exit code 2).
// Distinguished from runtime/IO errors (exit code 1).
type ValidationError struct {
	Msg string
}

func (e *ValidationError) Error() string { return e.Msg }

// SetConfigDirOverride sets an absolute path or restores environment/home lookup when empty.
func SetConfigDirOverride(path string) error {
	normalized, err := normalizeConfigDir(path)
	if err == nil {
		configDirOverride.Store(&normalized)
	}
	return err
}

func configuredConfigDir() string {
	if dir := configDirOverride.Load(); dir != nil {
		return *dir
	}
	return ""
}

func normalizeConfigDir(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("config directory must be an absolute path (got %q)", raw)
	}
	clean := filepath.Clean(raw)
	if clean == string(filepath.Separator) {
		return "", fmt.Errorf("config directory must not be the filesystem root")
	}
	info, err := os.Stat(clean)
	if err == nil && !info.IsDir() {
		return "", fmt.Errorf("config directory is not a directory: %s", clean)
	}
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("cannot inspect config directory %s: %w", clean, err)
	}
	return clean, nil
}

// configDir returns the configured path without creating it.
func configDir() (string, error) {
	if override := configuredConfigDir(); override != "" {
		return override, nil
	}
	if envPath, ok := os.LookupEnv(ConfigDirEnv); ok {
		if strings.TrimSpace(envPath) == "" {
			return "", fmt.Errorf("%s must be an absolute path when set", ConfigDirEnv)
		}
		return normalizeConfigDir(envPath)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	return filepath.Join(home, ".ttsbuddy"), nil
}

// Only writes should create the directory.
func ConfigDir() (string, error) {
	dir, err := configDir()
	if err == nil {
		err = ensureConfigDir(dir)
	}
	if err != nil {
		return "", err
	}
	return dir, nil
}

func ensureConfigDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("cannot create config directory: %w", err)
	}
	return nil
}

func statePath(name string) (string, error) {
	dir, err := configDir()
	if err != nil {
		if name == pendingAuthFile || name == "last_job.json" {
			err = fmt.Errorf("config directory: %w", err)
		}
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func ConfigPath() (string, error) { return statePath("config.json") }

// Missing files leave the caller's zero value intact. All other failures are reported.
func readJSON(filename string, target any, readError, parseError string) error {
	path, err := statePath(filename)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", readError, err)
	}
	if err = json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("%s: %w", parseError, err)
	}
	return nil
}

func Load() (*Config, error) {
	var cfg Config
	if err := readJSON("config.json", &cfg, "cannot read config file", "cannot parse config file"); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func Save(cfg *Config) error {
	dir, err := ConfigDir()
	if err != nil {
		return err
	}
	return writeIndented(filepath.Join(dir, "config.json"), "config", cfg)
}

func writeIndented(path, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot marshal %s: %w", name, err)
	}
	return atomicWriteFile(path, append(data, '\n'), 0600)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp.*")
	if err != nil {
		return fmt.Errorf("cannot create temp file: %w", err)
	}
	// Close even on failure, keeping the first error. Only rename a complete, private file.
	if _, err = f.Write(data); err != nil {
		err = fmt.Errorf("cannot write file: %w", err)
	} else if err = f.Chmod(perm); err != nil {
		err = fmt.Errorf("cannot set file permissions: %w", err)
	}
	if closed := f.Close(); err == nil {
		if closed != nil {
			err = fmt.Errorf("cannot close temp file: %w", closed)
		} else if err = os.Rename(f.Name(), path); err != nil {
			err = fmt.Errorf("cannot finalize file: %w", err)
		}
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func (c *Config) stringField(key string) *string {
	switch key {
	case "key", "api_key":
		return &c.APIKey
	case "voice":
		return &c.DefaultVoice
	case "language", "default_language":
		return &c.DefaultLanguage
	case "timeout":
		return &c.PollTimeout
	case "output_dir":
		return &c.OutputDir
	case "api_url":
		return &c.APIURL
	case "cli_auth_url":
		return &c.CLIAuthURL
	case "tts_api_base_url":
		return &c.TTSAPIBaseURL
	}
	return nil
}

func Get(cfg *Config, key string) (string, error) {
	switch key {
	case "speed":
		if cfg.DefaultSpeed == 0 {
			return "", nil
		}
		return FormatSpeed(cfg.DefaultSpeed), nil
	case "allow_custom_api_url":
		return strconv.FormatBool(cfg.AllowCustomAPIURL), nil
	}
	field := cfg.stringField(key)
	if field == nil {
		return "", fmt.Errorf("unknown config key: %s", key)
	}
	if field == &cfg.APIKey {
		return RedactKey(*field), nil
	}
	return *field, nil
}

const InvalidCredentialMessage = "credential must start with 'ttsb_' or 'ttsa_' and match the expected credential format"

// Set updates a single config value by key name and saves.
func Set(key, value string) error {
	return mutateAndSaveConfig(func(cfg *Config) (bool, error) {
		invalid := func(message string) (bool, error) { return false, &ValidationError{message} }
		switch key {
		case "speed":
			speed, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return invalid("invalid speed value: " + value)
			}
			if speed < 0.5 || speed > 1.5 {
				return invalid("speed must be between 0.5 and 1.5")
			}
			cfg.DefaultSpeed = speed
		case "allow_custom_api_url":
			allow, err := strconv.ParseBool(value)
			if err != nil {
				return invalid("invalid allow_custom_api_url value: " + value + " (use true or false)")
			}
			cfg.AllowCustomAPIURL = allow
		default:
			field := cfg.stringField(key)
			switch field {
			case nil:
				return invalid("unknown config key: " + key)
			case &cfg.APIKey:
				if !IsExternalCredential(value) {
					return invalid(InvalidCredentialMessage)
				}
			case &cfg.DefaultLanguage:
				if !IsValidLanguageCode(value) {
					return invalid("invalid language code: " + value)
				}
				value = NormalizeLanguageCode(value)
			case &cfg.PollTimeout:
				if _, err := time.ParseDuration(value); err != nil {
					return invalid("invalid timeout value: " + value + " (use Go duration syntax like 30s, 2m, 10m)")
				}
			}
			*field = value
			if (field == &cfg.DefaultVoice || field == &cfg.DefaultLanguage) &&
				IsRetiredRussianVoice(cfg.DefaultVoice, cfg.DefaultLanguage) {
				return invalid(RetiredRussianVoiceMessage)
			}
		}
		return true, nil
	})
}

func mutateAndSaveConfig(update func(*Config) (bool, error)) error {
	configMutationMu.Lock()
	defer configMutationMu.Unlock()

	lock, err := acquireConfigMutationLock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.release() }()

	cfg, err := Load()
	if err != nil {
		return err
	}
	changed, err := update(cfg)
	if err != nil || !changed {
		return err
	}
	return Save(cfg)
}

// CheckInsecureURL returns an error if the URL would send credentials over
// insecure HTTP to a non-localhost host. Returns nil if safe.
func CheckInsecureURL(rawURL string) error {
	return CheckCredentialedAPIURL(rawURL, true)
}

// CheckCredentialedAPIURL returns an error if a configured API URL is not a
// trusted destination for bearer credentials.
func CheckCredentialedAPIURL(rawURL string, allowCustom bool) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" {
		return nil
	}

	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())

	switch {
	case scheme != "http" && scheme != "https":
		return fmt.Errorf("refusing to send API key to unsupported API URL scheme %q", u.Scheme)
	case host == "":
		return fmt.Errorf("refusing to send API key to invalid API URL host")
	case isLocalAPIHost(host):
		return nil
	case scheme == "http":
		return fmt.Errorf("refusing to send API key over insecure HTTP to %s; use HTTPS or localhost", host)
	case allowCustom || isOfficialAPIHost(host):
		return nil
	}
	return fmt.Errorf("refusing to send API key to custom API URL host %q; set allow_custom_api_url=true or TTSBUDDY_ALLOW_CUSTOM_API_URL=true to opt in", host)
}

func isOfficialAPIHost(host string) bool {
	return host == "ttsbuddy.com" || host == "www.ttsbuddy.com" || host == "clerk.ttsbuddy.com"
}

func isLocalAPIHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// FormatSpeed formats a speed value preserving full precision.
// 1.0→"1", 1.25→"1.25", 0.8→"0.8"
func FormatSpeed(speed float64) string {
	return strconv.FormatFloat(speed, 'f', -1, 64)
}

func RedactKey(key string) string {
	if key == "" {
		return ""
	}
	kind, rest, _ := strings.Cut(key, "_")
	id, _, ok := strings.Cut(rest, "_")
	if ok && (kind == "ttsb" || kind == "ttsc" || kind == "ttsa") {
		return kind + "_" + id + "_..."
	}
	return "***"
}

var credentialBody = regexp.MustCompile(`^[0-9a-f]{8}_[0-9a-f]{48}$`)

func validCredential(value, prefix string) bool {
	kind, body, ok := strings.Cut(value, "_")
	return ok && kind == prefix && credentialBody.MatchString(body)
}

func IsSubscriptionCredential(credential string) bool {
	return validCredential(credential, "ttsb")
}

func IsManualSubscriptionCredential(credential string) bool {
	return IsSubscriptionCredential(credential)
}

func IsAgentCredential(credential string) bool {
	return validCredential(credential, "ttsa")
}

func IsExternalCredential(credential string) bool {
	return IsSubscriptionCredential(credential) || IsAgentCredential(credential)
}

func validCLICredential(value string) bool { return validCredential(value, "ttsc") }

const expiredWarning = "stored CLI session has expired; run either: ttsbuddy auth email or ttsbuddy auth browser"

func ActiveCLISession(cfg *Config, now time.Time) (*StoredCLISession, string) {
	if cfg == nil || cfg.CLISession == nil {
		return nil, ""
	}
	session := *cfg.CLISession
	if !validCLICredential(session.Credential) {
		return nil, "stored CLI session is malformed; ignoring it"
	}
	expires, err := time.Parse(time.RFC3339, session.ExpiresAt)
	if err != nil {
		return nil, "stored CLI session expiry is malformed; ignoring it"
	}
	if !expires.After(now) {
		return nil, expiredWarning
	}
	return &session, ""
}

func IsCLISessionExpired(cfg *Config, now time.Time) bool {
	_, warning := ActiveCLISession(cfg, now)
	return warning == expiredWarning
}

func sessionCredential(cfg *Config) string {
	if cfg == nil || cfg.CLISession == nil {
		return ""
	}
	return cfg.CLISession.Credential
}

// StoreCLISession atomically replaces only the expected prior CLI session.
func StoreCLISession(expectedPrior string, next StoredCLISession) error {
	if _, warning := ActiveCLISession(&Config{CLISession: &next}, time.Now()); warning != "" {
		return &ValidationError{Msg: "invalid CLI session"}
	}
	return replaceSession(expectedPrior, &next)
}

func ClearCLISession(expectedCredential string) error { return replaceSession(expectedCredential, nil) }

func replaceSession(expected string, next *StoredCLISession) error {
	return mutateAndSaveConfig(func(cfg *Config) (bool, error) {
		if sessionCredential(cfg) != expected {
			return false, fmt.Errorf("CLI session changed concurrently")
		}
		cfg.CLISession = next
		return true, nil
	})
}
