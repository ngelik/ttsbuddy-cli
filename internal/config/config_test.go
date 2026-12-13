package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingFile(t *testing.T) {
	// Override home to a temp dir
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned error for missing file: %v", err)
	}
	if cfg.APIKey != "" {
		t.Errorf("expected empty APIKey, got %q", cfg.APIKey)
	}
}

func TestConfigDirEnvIsUsedForAllPersistence(t *testing.T) {
	home := t.TempDir()
	explicit := filepath.Join(t.TempDir(), "isolated", "ttsbuddy")
	t.Setenv("HOME", home)
	t.Setenv(ConfigDirEnv, explicit)
	if err := SetConfigDirOverride(""); err != nil {
		t.Fatal(err)
	}

	if err := Save(&Config{DefaultVoice: "isolated-voice"}); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if loaded.DefaultVoice != "isolated-voice" {
		t.Fatalf("voice = %q, want isolated directory value", loaded.DefaultVoice)
	}
	if _, err := os.Stat(filepath.Join(home, ".ttsbuddy")); !os.IsNotExist(err) {
		t.Fatalf("default config directory was touched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(explicit, "config.json")); err != nil {
		t.Fatalf("isolated config file missing: %v", err)
	}

	cliCredential := "ttsc_" + strings.Repeat("a", 8) + "_" + strings.Repeat("b", 48)
	session := StoredCLISession{Credential: cliCredential, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	if err := StoreCLISession("", session); err != nil {
		t.Fatalf("StoreCLISession() error: %v", err)
	}
	loaded, err = Load()
	if err != nil || loaded.CLISession == nil || loaded.CLISession.Credential != cliCredential {
		t.Fatalf("isolated CLI session was not persisted: cfg=%+v err=%v", loaded, err)
	}
	if err := ClearCLISession(cliCredential); err != nil {
		t.Fatalf("ClearCLISession() error: %v", err)
	}

	jobID := "550e8400-e29b-41d4-a716-446655440000"
	if err := SaveLastJob(jobID); err != nil {
		t.Fatalf("SaveLastJob() error: %v", err)
	}
	lastJob, err := LoadLastJob()
	if err != nil || lastJob == nil || lastJob.JobID != jobID {
		t.Fatalf("isolated last job was not persisted: job=%+v err=%v", lastJob, err)
	}
	loginLock, err := AcquireLoginLock()
	if err != nil {
		t.Fatalf("AcquireLoginLock() error: %v", err)
	}
	if err := loginLock.Release(); err != nil {
		t.Fatalf("Release login lock: %v", err)
	}
	for _, name := range []string{"last_job.json", "auth-login.lock", "config-mutation.lock"} {
		if _, err := os.Stat(filepath.Join(explicit, name)); err != nil {
			t.Fatalf("isolated %s missing: %v", name, err)
		}
	}
}

func TestConfigDirRejectsRelativeAndFilePaths(t *testing.T) {
	t.Setenv(ConfigDirEnv, "relative/ttsbuddy")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative config directory error = %v", err)
	}

	filePath := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(filePath, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ConfigDirEnv, filePath)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("file config directory error = %v", err)
	}

	for _, value := range []string{"", "   ", string(filepath.Separator)} {
		t.Setenv(ConfigDirEnv, value)
		if _, err := Load(); err == nil {
			t.Fatalf("config directory %q should fail closed", value)
		}
	}
}

func TestConfigDirOverrideTakesPrecedenceOverEnvironment(t *testing.T) {
	envDir := filepath.Join(t.TempDir(), "env")
	flagDir := filepath.Join(t.TempDir(), "flag")
	t.Setenv(ConfigDirEnv, envDir)
	if err := SetConfigDirOverride(flagDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetConfigDirOverride("") })

	if err := Save(&Config{DefaultVoice: "flag-voice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(flagDir, "config.json")); err != nil {
		t.Fatalf("flag directory was not used: %v", err)
	}
	if _, err := os.Stat(filepath.Join(envDir, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("environment directory unexpectedly used: %v", err)
	}
}

func TestSaveAndLoad(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	original := &Config{
		APIKey:       "ttsb_abcd1234_secret123",
		DefaultVoice: "voice:en-gb-emma",
		DefaultSpeed: 0.8,
		PollTimeout:  "5m",
	}

	if err := Save(original); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	// Check file permissions
	path := filepath.Join(tmp, ".ttsbuddy", "config.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config file not found: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("expected 0600 permissions, got %04o", perm)
	}

	// Check dir permissions
	dirInfo, err := os.Stat(filepath.Join(tmp, ".ttsbuddy"))
	if err != nil {
		t.Fatalf("config dir not found: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0700 {
		t.Errorf("expected 0700 dir permissions, got %04o", perm)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if loaded.APIKey != original.APIKey {
		t.Errorf("APIKey: got %q, want %q", loaded.APIKey, original.APIKey)
	}
	if loaded.DefaultVoice != original.DefaultVoice {
		t.Errorf("Voice: got %q, want %q", loaded.DefaultVoice, original.DefaultVoice)
	}
	if loaded.DefaultSpeed != original.DefaultSpeed {
		t.Errorf("Speed: got %v, want %v", loaded.DefaultSpeed, original.DefaultSpeed)
	}
}

func TestSetAndGet(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	if err := Set("voice", "voice:en-us-michael"); err != nil {
		t.Fatalf("Set voice: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultVoice != "voice:en-us-michael" {
		t.Errorf("voice: got %q, want %q", cfg.DefaultVoice, "voice:en-us-michael")
	}
}

func TestSetInvalidSpeed(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	if err := Set("speed", "2.0"); err == nil {
		t.Error("expected error for speed=2.0, got nil")
	}
	if err := Set("speed", "0.3"); err == nil {
		t.Error("expected error for speed=0.3, got nil")
	}
	if err := Set("speed", "abc"); err == nil {
		t.Error("expected error for speed=abc, got nil")
	}
}

func TestSetUnknownKey(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	if err := Set("nonexistent", "value"); err == nil {
		t.Error("expected error for unknown key, got nil")
	}
}

func TestRedactKey(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"ttsb_a1b2c3d4_e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2e3f4a5b6c7d8", "ttsb_a1b2c3d4_..."},
		{"ttsa_a1b2c3d4_e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2e3f4a5b6c7d8", "ttsa_a1b2c3d4_..."},
		{"ttsb_short_secret", "ttsb_short_..."},
		{"", ""},
		{"not_a_key", "***"},
		{"ttsb_nounderscore", "***"},
	}
	for _, tt := range tests {
		got := RedactKey(tt.input)
		if got != tt.want {
			t.Errorf("RedactKey(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func fixtureCredential(prefix string, public, secret byte) string {
	return prefix + "_" + strings.Repeat(string(public), 8) + "_" + strings.Repeat(string(secret), 48)
}

func TestCLISessionStoragePreservesUnrelatedConfigAndCompares(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	permanent := fixtureCredential("ttsb", 'a', 'b')
	first := fixtureCredential("ttsc", 'c', 'd')
	second := fixtureCredential("ttsc", 'e', 'f')
	if err := Save(&Config{APIKey: permanent, DefaultVoice: "voice", CLIAuthURL: "https://example.test/auth"}); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if err := StoreCLISession("", StoredCLISession{Credential: first, ExpiresAt: expires}); err != nil {
		t.Fatal(err)
	}
	if err := StoreCLISession("", StoredCLISession{Credential: second, ExpiresAt: expires}); err == nil {
		t.Fatal("expected compare conflict")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey != permanent || cfg.DefaultVoice != "voice" || cfg.CLISession.Credential != first {
		t.Fatalf("config not preserved: %#v", cfg)
	}
	if err := ClearCLISession(first); err != nil {
		t.Fatal(err)
	}
	cfg, _ = Load()
	if cfg.CLISession != nil || cfg.APIKey != permanent {
		t.Fatalf("clear changed unrelated config: %#v", cfg)
	}
	path, _ := ConfigPath()
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0600 {
		t.Fatalf("mode = %o", stat.Mode().Perm())
	}
}

func TestActiveCLISessionValidation(t *testing.T) {
	now := time.Now().UTC()
	valid := fixtureCredential("ttsc", 'a', 'b')
	for name, cfg := range map[string]*Config{
		"malformed token":  {CLISession: &StoredCLISession{Credential: "bad", ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)}},
		"malformed expiry": {CLISession: &StoredCLISession{Credential: valid, ExpiresAt: "bad"}},
		"expired":          {CLISession: &StoredCLISession{Credential: valid, ExpiresAt: now.Add(-time.Second).Format(time.RFC3339)}},
	} {
		t.Run(name, func(t *testing.T) {
			session, warning := ActiveCLISession(cfg, now)
			if session != nil || warning == "" {
				t.Fatalf("session=%v warning=%q", session, warning)
			}
			if name == "expired" {
				if !strings.Contains(warning, "ttsbuddy auth email") || !strings.Contains(warning, "ttsbuddy auth browser") {
					t.Fatalf("expired warning=%q, want both email and browser login methods", warning)
				}
				if strings.Contains(warning, "auth email | auth browser") {
					t.Fatalf("expired warning emitted a shell-pipe suggestion: %q", warning)
				}
			}
		})
	}
	session, warning := ActiveCLISession(&Config{CLISession: &StoredCLISession{Credential: valid, ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)}}, now)
	if session == nil || warning != "" {
		t.Fatalf("session=%v warning=%q", session, warning)
	}
}

func TestResolvePrecedence(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	// Config file has voice=voice:en-us-bella
	cfg := &Config{DefaultVoice: "voice:en-us-bella"}

	// Env var overrides config
	t.Setenv("TTSBUDDY_VOICE", "voice:en-gb-emma")

	resolved, _ := Resolve(cfg, FlagValues{})
	if resolved.Voice != "voice:en-gb-emma" {
		t.Errorf("env should override config: got %q", resolved.Voice)
	}

	// Flag overrides env
	flagVoice := "voice:en-us-adam"
	resolved, _ = Resolve(cfg, FlagValues{Voice: &flagVoice})
	if resolved.Voice != "voice:en-us-adam" {
		t.Errorf("flag should override env: got %q", resolved.Voice)
	}
}

func TestResolveCredentialPrecedenceIncludesActiveCLISession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	permanent := fixtureCredential("ttsb", 'a', 'b')
	cli := fixtureCredential("ttsc", 'c', 'd')
	environment := fixtureCredential("ttsb", 'e', 'f')
	flag := fixtureCredential("ttsb", '1', '2')
	cfg := &Config{APIKey: permanent, CLISession: &StoredCLISession{Credential: cli, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}
	resolved, _ := Resolve(cfg, FlagValues{})
	if resolved.APIKey != cli {
		t.Fatalf("CLI = %q", resolved.APIKey)
	}
	t.Setenv("TTSBUDDY_API_KEY", environment)
	resolved, _ = Resolve(cfg, FlagValues{})
	if resolved.APIKey != environment {
		t.Fatalf("env = %q", resolved.APIKey)
	}
	resolved, _ = Resolve(cfg, FlagValues{APIKey: &flag})
	if resolved.APIKey != flag {
		t.Fatalf("flag = %q", resolved.APIKey)
	}
}

func TestResolveMalformedEnvironmentAPIKeyIgnored(t *testing.T) {
	t.Setenv("TTSBUDDY_API_KEY", "ttsb_abcd1234_secret")
	stored := fixtureCredential("ttsb", 'c', 'd')
	resolved, warnings := Resolve(&Config{APIKey: stored}, FlagValues{})
	if resolved.APIKey != stored {
		t.Fatalf("malformed env API key should not win, got %q", resolved.APIKey)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "invalid TTSBUDDY_API_KEY") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestAgentCredentialAcceptedThroughExternalInputs(t *testing.T) {
	agent := fixtureCredential("ttsa", 'e', 'f')
	permanent := fixtureCredential("ttsb", 'a', 'b')
	cli := fixtureCredential("ttsc", 'c', 'd')
	cfg := &Config{APIKey: permanent, CLISession: &StoredCLISession{Credential: cli, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}

	resolved, warnings := Resolve(&Config{APIKey: agent}, FlagValues{})
	if len(warnings) != 0 || resolved.APIKey != agent {
		t.Fatalf("stored agent credential resolved=%q warnings=%v", resolved.APIKey, warnings)
	}
	t.Setenv("TTSBUDDY_API_KEY", agent)
	resolved, warnings = Resolve(cfg, FlagValues{})
	if len(warnings) != 0 || resolved.APIKey != agent {
		t.Fatalf("environment agent credential resolved=%q warnings=%v", resolved.APIKey, warnings)
	}
	flag := agent
	resolved, warnings = Resolve(cfg, FlagValues{APIKey: &flag})
	if len(warnings) != 0 || resolved.APIKey != agent {
		t.Fatalf("flag agent credential resolved=%q warnings=%v", resolved.APIKey, warnings)
	}

	t.Setenv("TTSBUDDY_API_KEY", "")
	resolved, warnings = Resolve(cfg, FlagValues{})
	if len(warnings) != 0 || resolved.APIKey != cli {
		t.Fatalf("active CLI session should remain preferred without external agent credential: resolved=%q warnings=%v", resolved.APIKey, warnings)
	}
}

func TestSetAgentCredentialPreservesShapeAndRedacts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	agent := fixtureCredential("ttsa", '1', '2')
	if err := Set("key", agent); err != nil {
		t.Fatalf("Set agent credential: %v", err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey != agent {
		t.Fatalf("stored credential = %q", cfg.APIKey)
	}
	if got := RedactKey(cfg.APIKey); got != "ttsa_11111111_..." {
		t.Fatalf("redacted agent credential = %q", got)
	}
}

func TestResolveMalformedStoredAPIKeyIgnored(t *testing.T) {
	resolved, warnings := Resolve(&Config{APIKey: "ttsb_abcd1234_secret"}, FlagValues{})
	if resolved.APIKey != "" {
		t.Fatalf("malformed stored API key should not resolve, got %q", resolved.APIKey)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "stored API key is malformed") {
		t.Fatalf("warnings = %v", warnings)
	}
}
func TestResolveDefaults(t *testing.T) {
	cfg := &Config{}
	resolved, _ := Resolve(cfg, FlagValues{})

	if resolved.APIURL != DefaultAPIURL {
		t.Errorf("APIURL: got %q, want %q", resolved.APIURL, DefaultAPIURL)
	}
	if resolved.Voice != DefaultVoice {
		t.Errorf("Voice: got %q, want %q", resolved.Voice, DefaultVoice)
	}
	if resolved.Speed != DefaultSpeed {
		t.Errorf("Speed: got %v, want %v", resolved.Speed, DefaultSpeed)
	}
	if resolved.PollTimeout != DefaultPollTimeout {
		t.Errorf("PollTimeout: got %q, want %q", resolved.PollTimeout, DefaultPollTimeout)
	}
}

func TestLastJobRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	jobID := "550e8400-e29b-41d4-a716-446655440000"
	if err := SaveLastJob(jobID); err != nil {
		t.Fatalf("SaveLastJob: %v", err)
	}

	lj, err := LoadLastJob()
	if err != nil {
		t.Fatalf("LoadLastJob error: %v", err)
	}
	if lj == nil {
		t.Fatal("LoadLastJob returned nil")
		return
	}
	if lj.JobID != jobID {
		t.Errorf("JobID: got %q, want %q", lj.JobID, jobID)
	}
	if lj.Timestamp.IsZero() {
		t.Error("Timestamp should not be zero")
	}
}

func TestLastJobMissing(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	lj, err := LoadLastJob()
	if err != nil {
		t.Errorf("missing file should not error: %v", err)
	}
	if lj != nil {
		t.Errorf("expected nil for missing last_job.json, got %+v", lj)
	}
}

func TestLastJobCorrupt(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	dir := filepath.Join(tmp, ".ttsbuddy")
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "last_job.json"), []byte("{corrupt"), 0600)

	lj, err := LoadLastJob()
	if err == nil {
		t.Error("corrupt file should return error")
	}
	if lj != nil {
		t.Error("corrupt file should return nil job")
	}
}

func TestIsValidKey(t *testing.T) {
	if !IsValidKey("key") {
		t.Error("'key' should be valid")
	}
	if !IsValidKey("voice") {
		t.Error("'voice' should be valid")
	}
	if IsValidKey("bogus") {
		t.Error("'bogus' should be invalid")
	}
}

func TestGetAllKeys(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cfg := &Config{
		APIKey:        "ttsb_abc_secret",
		DefaultVoice:  "voice:en-gb-emma",
		DefaultSpeed:  0.8,
		PollTimeout:   "5m",
		OutputDir:     "/tmp",
		APIURL:        "https://example.com",
		TTSAPIBaseURL: "https://tts.example.com",
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	// Key should be redacted
	val, _ := Get(loaded, "key")
	if val != "ttsb_abc_..." {
		t.Errorf("key should be redacted, got %q", val)
	}

	val, _ = Get(loaded, "voice")
	if val != "voice:en-gb-emma" {
		t.Errorf("voice: got %q", val)
	}

	val, _ = Get(loaded, "speed")
	if val != "0.8" {
		t.Errorf("speed: got %q", val)
	}

	_, err = Get(loaded, "nonexistent")
	if err == nil {
		t.Error("expected error for unknown key")
	}
}

func TestSetTimeoutValid(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	if err := Set("timeout", "5m"); err != nil {
		t.Errorf("5m should be valid: %v", err)
	}
	if err := Set("timeout", "30s"); err != nil {
		t.Errorf("30s should be valid: %v", err)
	}
}

func TestSetTimeoutInvalid(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	err := Set("timeout", "garbage")
	if err == nil {
		t.Error("expected error for invalid timeout")
	}
	if _, ok := err.(*ValidationError); !ok {
		t.Errorf("expected *ValidationError, got %T", err)
	}
}

func TestValidationErrorType(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	err := Set("speed", "bad")
	if _, ok := err.(*ValidationError); !ok {
		t.Errorf("speed validation: expected *ValidationError, got %T", err)
	}

	err = Set("timeout", "bad")
	if _, ok := err.(*ValidationError); !ok {
		t.Errorf("timeout validation: expected *ValidationError, got %T", err)
	}
}

func TestAtomicWriteNoTempLeftover(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cfg := &Config{DefaultVoice: "voice:en-us-heart"}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}

	// No .tmp files should remain
	dir := filepath.Join(tmp, ".ttsbuddy")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" && e.Name() != "config.json" {
			t.Errorf("unexpected file in config dir: %s", e.Name())
		}
	}
}

func TestLoadMalformedJSON(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	dir := filepath.Join(tmp, ".ttsbuddy")
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte("{not json}"), 0600)

	_, err := Load()
	if err == nil {
		t.Error("expected error for malformed JSON")
	}
}

func TestLoadDoesNotCreateDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	// Load should NOT create ~/.ttsbuddy
	_, _ = Load()

	dir := filepath.Join(tmp, ".ttsbuddy")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("Load should not create config directory")
	}
}

func TestCheckInsecureURL(t *testing.T) {
	cases := []struct {
		url     string
		wantErr bool
	}{
		{"https://api.example.com", false},
		{"http://localhost:54321/api", false},
		{"http://127.0.0.1:8080/api", false},
		{"http://[::1]:8080/api", false},
		{"http://evil.com/api", true},
		{"http://internal.corp/api", true},
		{"", false},
		{"not-a-url", false},
	}
	for _, tc := range cases {
		err := CheckInsecureURL(tc.url)
		if tc.wantErr && err == nil {
			t.Errorf("CheckInsecureURL(%q) should error", tc.url)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("CheckInsecureURL(%q) should not error, got: %v", tc.url, err)
		}
	}
}

func TestCheckCredentialedAPIURL(t *testing.T) {
	tests := []struct {
		name        string
		rawURL      string
		allowCustom bool
		wantErr     bool
	}{
		{name: "default www host allowed", rawURL: "https://www.ttsbuddy.com/v1/agent-tts", wantErr: false},
		{name: "apex prod host allowed", rawURL: "https://ttsbuddy.com/v1/agent-tts", wantErr: false},
		{name: "localhost http allowed for dev", rawURL: "http://localhost:54321/v1/agent-tts", wantErr: false},
		{name: "loopback http allowed for tests", rawURL: "http://127.0.0.1:8080/v1/agent-tts", wantErr: false},
		{name: "ipv6 loopback http allowed for tests", rawURL: "http://[::1]:8080/v1/agent-tts", wantErr: false},
		{name: "custom https denied by default", rawURL: "https://api.example.com/v1/agent-tts", wantErr: true},
		{name: "custom https allowed with explicit opt in", rawURL: "https://api.example.com/v1/agent-tts", allowCustom: true, wantErr: false},
		{name: "non-local http denied even with opt in", rawURL: "http://api.example.com/v1/agent-tts", allowCustom: true, wantErr: true},
		{name: "unsupported scheme denied", rawURL: "ftp://ttsbuddy.com/v1/agent-tts", allowCustom: true, wantErr: true},
		{name: "unsupported localhost scheme denied", rawURL: "ftp://localhost/v1/agent-tts", allowCustom: true, wantErr: true},
		{name: "hostless unsupported scheme denied", rawURL: "file:///tmp/api", allowCustom: true, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckCredentialedAPIURL(tt.rawURL, tt.allowCustom)
			if tt.wantErr && err == nil {
				t.Fatalf("CheckCredentialedAPIURL(%q, %v) returned nil, want error", tt.rawURL, tt.allowCustom)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("CheckCredentialedAPIURL(%q, %v) returned error: %v", tt.rawURL, tt.allowCustom, err)
			}
		})
	}
}

func TestResolveAllowCustomAPIURL(t *testing.T) {
	t.Setenv("TTSBUDDY_ALLOW_CUSTOM_API_URL", "")

	cfg := &Config{AllowCustomAPIURL: true}
	resolved, warnings := Resolve(cfg, FlagValues{})
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if !resolved.AllowCustomAPIURL {
		t.Fatal("config AllowCustomAPIURL should resolve to true")
	}

	t.Setenv("TTSBUDDY_ALLOW_CUSTOM_API_URL", "false")
	resolved, warnings = Resolve(cfg, FlagValues{})
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if resolved.AllowCustomAPIURL {
		t.Fatal("env false should override config true")
	}
}

func TestResolveAllowCustomAPIURLWarning(t *testing.T) {
	t.Setenv("TTSBUDDY_ALLOW_CUSTOM_API_URL", "sometimes")
	resolved, warnings := Resolve(&Config{}, FlagValues{})
	if resolved.AllowCustomAPIURL {
		t.Fatal("invalid env value should not enable custom API URLs")
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings: got %d, want 1 (%v)", len(warnings), warnings)
	}
	if !strings.Contains(warnings[0], "invalid TTSBUDDY_ALLOW_CUSTOM_API_URL") {
		t.Fatalf("warning should mention invalid env var, got %q", warnings[0])
	}
}

func TestResolveClerkFrontendAPIURLUsesEnvironmentOptIn(t *testing.T) {
	t.Setenv("TTSBUDDY_CLERK_FRONTEND_API_URL", "https://clerk.example.test")
	t.Setenv("TTSBUDDY_ALLOW_CUSTOM_API_URL", "true")

	resolved, warnings := Resolve(&Config{}, FlagValues{})
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if resolved.ClerkFrontendAPIURL != "https://clerk.example.test" {
		t.Fatalf("ClerkFrontendAPIURL = %q, want environment override", resolved.ClerkFrontendAPIURL)
	}
}

func TestResolveClerkFrontendAPIURLRejectsWithoutEnvironmentOptIn(t *testing.T) {
	t.Setenv("TTSBUDDY_CLERK_FRONTEND_API_URL", "https://clerk.example.test")
	t.Setenv("TTSBUDDY_ALLOW_CUSTOM_API_URL", "false")

	resolved, warnings := Resolve(&Config{}, FlagValues{})
	if resolved.ClerkFrontendAPIURL != DefaultClerkFAPIURL {
		t.Fatalf("ClerkFrontendAPIURL = %q, want shipped default", resolved.ClerkFrontendAPIURL)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "ignoring TTSBUDDY_CLERK_FRONTEND_API_URL") {
		t.Fatalf("warnings = %v, want one opt-in warning", warnings)
	}
}

func TestFormatSpeed(t *testing.T) {
	cases := []struct {
		input float64
		want  string
	}{
		{1.0, "1"},
		{1.25, "1.25"},
		{0.8, "0.8"},
		{0.5, "0.5"},
		{1.5, "1.5"},
		{1.125, "1.125"},
	}
	for _, tc := range cases {
		got := FormatSpeed(tc.input)
		if got != tc.want {
			t.Errorf("FormatSpeed(%v) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestResolveEnvSpeedWarning(t *testing.T) {
	t.Setenv("TTSBUDDY_SPEED", "notanumber")
	_, warnings := Resolve(&Config{}, FlagValues{})
	found := false
	for _, w := range warnings {
		if len(w) > 0 {
			found = true
		}
	}
	if !found {
		t.Error("expected warning for invalid TTSBUDDY_SPEED")
	}
}

func TestResolveEnvTimeoutWarning(t *testing.T) {
	t.Setenv("TTSBUDDY_TIMEOUT", "notaduration")
	_, warnings := Resolve(&Config{}, FlagValues{})
	found := false
	for _, w := range warnings {
		if len(w) > 0 {
			found = true
		}
	}
	if !found {
		t.Error("expected warning for invalid TTSBUDDY_TIMEOUT")
	}
}
