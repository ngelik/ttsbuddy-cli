package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigShowResolved(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, append(
		envForTest(home, "", "ttsb_test_abc"),
		"TTSBUDDY_VOICE=voice:en-gb-emma",
	), "config")
	assertExitCode(t, r, 0)
	// Should show resolved value from env
	assertContains(t, r.Stdout, "voice:en-gb-emma", "stdout")
	// Key should be redacted
	assertContains(t, r.Stdout, "ttsb_aaaaaaaa_...", "stdout")
	assertNotContains(t, r.Stdout, strings.Repeat("b", 48), "stdout should not contain secret")
}

func TestConfigDirFlagOverridesEnvAndDoesNotFallBack(t *testing.T) {
	home := t.TempDir()
	envDir := filepath.Join(t.TempDir(), "env-config")
	flagDir := filepath.Join(t.TempDir(), "flag-config")
	env := []string{
		"HOME=" + home,
		"TTSBUDDY_CONFIG_DIR=" + envDir,
	}

	r := runCLI(t, env, "--config-dir", flagDir, "config", "set", "voice", "voice:en-gb-emma")
	assertExitCode(t, r, 0)
	if _, err := os.Stat(filepath.Join(flagDir, "config.json")); err != nil {
		t.Fatalf("flag directory was not used: %v", err)
	}
	if _, err := os.Stat(filepath.Join(envDir, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("environment directory unexpectedly used: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".ttsbuddy")); !os.IsNotExist(err) {
		t.Fatalf("default directory was touched: %v", err)
	}

	for _, value := range []string{"relative-config", "", "   ", string(filepath.Separator)} {
		r = runCLI(t, env, "--config-dir", value, "config", "set", "voice", "should-fail")
		assertExitCode(t, r, 1)
		if !strings.Contains(r.Stderr, "config-dir") && !strings.Contains(r.Stderr, "config directory") {
			t.Fatalf("invalid config-dir %q error = %q", value, r.Stderr)
		}
		if _, err := os.Stat(filepath.Join(home, ".ttsbuddy")); !os.IsNotExist(err) {
			t.Fatalf("invalid flag %q touched default directory: %v", value, err)
		}
	}
}

func TestConfigHelpListsAcceptedAliases(t *testing.T) {
	result := runCLI(t, []string{"HOME=" + t.TempDir()}, "config", "--help")
	assertExitCode(t, result, 0)
	assertContains(t, result.Stdout, "api_key", "stdout")
	assertContains(t, result.Stdout, "default_language", "stdout")
}

func TestConfigJSON(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_abc"), "config", "--json")
	assertExitCode(t, r, 0)
	assertValidJSON(t, r.Stdout)

	var cfg map[string]interface{}
	_ = json.Unmarshal([]byte(r.Stdout), &cfg)
	if key, ok := cfg["APIKey"].(string); ok {
		assertContains(t, key, "...", "key should be redacted in JSON")
	}
}

func TestConfigGetVoice(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, append(
		envForTest(home, "", "ttsb_test_key"),
		"TTSBUDDY_VOICE=voice:en-us-adam",
	), "config", "get", "voice")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "voice:en-us-adam", "stdout")
}

func TestConfigGetKeyRedacted(t *testing.T) {
	home := t.TempDir()
	key := "ttsb_" + strings.Repeat("c", 8) + "_" + strings.Repeat("d", 48)
	r := runCLI(t, envForTest(home, "", key), "config", "get", "key")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "ttsb_cccccccc_...", "stdout")
	assertNotContains(t, r.Stdout, strings.Repeat("d", 48), "stdout should not contain secret")
}

func TestConfigSetKey(t *testing.T) {
	home := t.TempDir()
	key := "ttsb_" + strings.Repeat("1", 8) + "_" + strings.Repeat("2", 48)
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "key", key)
	assertExitCode(t, r, 0)
	assertContains(t, r.Stderr, "ttsb_11111111_...", "stderr should show redacted confirmation")

	// Verify persisted
	data, _ := os.ReadFile(filepath.Join(home, ".ttsbuddy", "config.json"))
	assertContains(t, string(data), key, "config file should contain full key")
}

func TestConfigSetBadKey(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "key", "badformat")
	assertExitCode(t, r, 2)

	r = runCLI(t, envForTest(home, "", ""), "config", "set", "key", "ttsb_abcd1234_secret")
	assertExitCode(t, r, 2)
}

func TestConfigSetSpeed(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "speed", "0.8")
	assertExitCode(t, r, 0)
}

func TestConfigSetBadSpeed(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "speed", "1.0junk")
	assertExitCode(t, r, 2)

	r2 := runCLI(t, envForTest(home, "", ""), "config", "set", "speed", "3.0")
	assertExitCode(t, r2, 2)
}

func TestConfigSetTimeout(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "timeout", "5m")
	assertExitCode(t, r, 0)
}

func TestConfigSetAllowCustomAPIURL(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "allow_custom_api_url", "true")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stderr, "allow_custom_api_url set: true", "stderr")

	r = runCLI(t, envForTest(home, "", ""), "config", "get", "allow_custom_api_url")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "true", "stdout")
}

func TestConfigSetAllowCustomAPIURLInvalid(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "allow_custom_api_url", "sometimes")
	assertExitCode(t, r, 2)
	assertContains(t, r.Stderr, "invalid allow_custom_api_url", "stderr")
}

func TestConfigSetBadTimeout(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "timeout", "garbage")
	assertExitCode(t, r, 2)
}

func TestConfigSetUnknownKey(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", ""), "config", "set", "bogus", "value")
	assertExitCode(t, r, 2)
}

func TestConfigGetSpeed(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "config", "get", "speed")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "1.2", "stdout")
}

func TestConfigGetTimeout(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "config", "get", "timeout")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "10m", "stdout")
}

func TestConfigGetOutputDir(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "config", "get", "output_dir")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, ".", "stdout")
}

func TestConfigGetApiUrl(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "config", "get", "api_url")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "ttsbuddy.com", "stdout")
}

func TestConfigGetUnknownKey(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, envForTest(home, "", "ttsb_test_key"), "config", "get", "nonexistent")
	assertExitCode(t, r, 2)
}

func TestConfigGetWithEnvOverride(t *testing.T) {
	home := t.TempDir()
	r := runCLI(t, append(
		envForTest(home, "", "ttsb_test_key"),
		"TTSBUDDY_VOICE=voice:en-gb-emma",
	), "config", "get", "voice")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "voice:en-gb-emma", "stdout should show env override")
}

func TestConfigSetVoiceChecksLegacyIDsBeforePersisting(t *testing.T) {
	dir := t.TempDir()
	env := append(envForTest(t.TempDir(), "", ""), "TTSBUDDY_CONFIG_DIR="+dir)
	offline := append(env, "TTSBUDDY_TTS_API_BASE_URL=http://127.0.0.1:1")
	set := func(env []string, voice string, want int) {
		t.Helper()
		r := runCLI(t, env, "config", "set", "voice", voice)
		assertExitCode(t, r, want)
	}
	checkSaved := func(want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		assertContains(t, string(data), want, "saved config")
		assertNotContains(t, string(data), "af_heart", "saved config")
	}
	set(offline, " VOICE:EN-GB-EMMA ", 0)
	set(env, "invalid:af_heart", 2)
	set(env, "HOSTED:af_heart", 2)
	set(offline, "hosted:af_heart", 1)
	checkSaved("voice:en-gb-emma")
	set(env, "hosted:af_heart", 0)
	checkSaved("voice:en-us-heart")
}

func TestRetiredRussianPreferencesRequireExplicitSelection(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ttsbuddy")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	stale := `{"default_voice":"st_f4","default_language":"ru_RU","default_speed":1.3}`
	if err := os.WriteFile(path, []byte(stale), 0600); err != nil {
		t.Fatal(err)
	}
	apiSrv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected API request for retired voice")
		w.WriteHeader(http.StatusBadRequest)
	}))
	env := envForTest(home, apiSrv, "ttsb_test_key")
	for _, args := range [][]string{{"speak", "Привет"}, {"config", "set", "voice", "M1+a"}} {
		r := runCLI(t, env, args...)
		assertExitCode(t, r, 2)
		for _, id := range []string{"ru_m", "ru_f"} {
			assertContains(t, r.Stderr, id, "reselection")
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != stale {
		t.Fatal("saved preference changed without an explicit replacement")
	}
	assertExitCode(t, runCLI(t, env, "config", "set", "voice", "ru_f"), 0)
	assertContains(t, runCLI(t, env, "config", "get", "voice").Stdout, "ru_f", "new selection")
	assertContains(t, runCLI(t, env, "config", "get", "speed").Stdout, "1.3", "preserved speed")
	assertExitCode(t, runCLI(t, env, "config", "set", "language", "uk"), 0)
	assertExitCode(t, runCLI(t, env, "config", "set", "voice", "st_f4"), 0)
	assertExitCode(t, runCLI(t, env, "config", "set", "language", "ru-RU"), 2)
}
