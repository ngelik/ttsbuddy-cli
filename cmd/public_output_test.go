package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

const (
	fixtureBackendEngine  = "backend-engine-fixture-secret"
	fixtureBackendVoice   = "backend-native-voice-fixture-secret"
	fixtureBackendVersion = "backend-revision-fixture-secret"
	fixtureSignedURL      = "?signature=fixture-signature"
)

func TestStatusAndDownloadJSONHideBackendMetadata(t *testing.T) {
	outputDir := t.TempDir()
	apiServer := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio.mp3" {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("synthetic audio"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":   true,
			"status":    "completed",
			"job_id":    "public-output-fixture-job",
			"audio_url": apiServerURL(r) + "/audio.mp3" + fixtureSignedURL,
			"audio": map[string]any{
				"format":           "mp3",
				"voice":            "provider:af_heart",
				"speed":            1.1,
				"effective_engine": fixtureBackendEngine,
				"native_voice":     fixtureBackendVoice,
				"model_revision":   fixtureBackendVersion,
			},
			"progress": map[string]string{
				"phase":   "processing",
				"message": fixtureBackendEngine,
			},
		})
	}))

	home := t.TempDir()
	env := append(envForTest(home, apiServer, "ttsb_test_key"), "TTSBUDDY_TTS_API_BASE_URL=https://voices.fixture.test/api/v1/voices")
	status := runCLI(t, env, "status", "public-output-fixture-job", "--json")
	assertExitCode(t, status, 0)
	assertPublicRuntimeFieldsAbsent(t, status.Stdout)
	assertPublicResponseFields(t, status.Stdout)
	assertContains(t, status.Stdout, apiServer+"/audio.mp3"+fixtureSignedURL, "signed audio URL")

	download := runCLI(t, env, "download", "public-output-fixture-job", "--output-dir", outputDir, "--json")
	assertExitCode(t, download, 0)
	assertPublicRuntimeFieldsAbsent(t, download.Stdout)
	assertPublicResponseFields(t, download.Stdout)
	assertContains(t, download.Stdout, apiServer+"/audio.mp3"+fixtureSignedURL, "signed audio URL")
	payload := publicOutputObject(t, download.Stdout)
	metadata, _ := payload["download"].(map[string]any)
	path, _ := metadata["path"].(string)
	if !strings.HasSuffix(filepath.Base(path), "-voiceenusheart.mp3") {
		t.Fatalf("auto filename should use the public voice ID, got %q", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("downloaded file not found at %q: %v", path, err)
	}
}

func assertPublicResponseFields(t *testing.T, output string) {
	t.Helper()
	payload := publicOutputObject(t, output)
	audio, _ := payload["audio"].(map[string]any)
	if audio["voice"] != "voice:en-us-heart" {
		t.Errorf("public audio voice = %#v, want voice:en-us-heart", audio["voice"])
	}
	progress, _ := payload["progress"].(map[string]any)
	if progress["message"] != "Processing audio" {
		t.Errorf("public progress message = %#v, want safe label", progress["message"])
	}
}

func publicOutputObject(t *testing.T, output string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(output), &payload); err != nil {
		t.Fatalf("decode public output: %v", err)
	}
	return payload
}

func TestConfigVoiceOutputMapsKnownIDsAndPreservesUnrelatedValues(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"provider:af_heart", "voice:en-us-heart"},
		{"custom-user-voice-label", "custom-user-voice-label"},
	} {
		home := t.TempDir()
		env := append(envForTest(home, "", "ttsb_test_key"),
			"TTSBUDDY_TTS_API_BASE_URL=https://voices.fixture.test/api/v1/voices",
			"TTSBUDDY_VOICE="+tc.input,
		)

		got := runCLI(t, env, "config", "get", "voice")
		assertExitCode(t, got, 0)
		if strings.TrimSpace(got.Stdout) != tc.want {
			t.Errorf("config get voice = %q, want %q", strings.TrimSpace(got.Stdout), tc.want)
		}

		jsonOutput := runCLI(t, env, "config", "--json")
		assertExitCode(t, jsonOutput, 0)
		var resolved map[string]any
		if err := json.Unmarshal([]byte(jsonOutput.Stdout), &resolved); err != nil {
			t.Fatal(err)
		}
		if resolved["Voice"] != tc.want {
			t.Errorf("config JSON voice = %#v, want %q", resolved["Voice"], tc.want)
		}
	}
}

func TestRenderProgressDoesNotEchoProviderMessage(t *testing.T) {
	resp := &api.TTSResponse{
		Progress: &api.Progress{Phase: "processing", Message: fixtureBackendEngine},
	}
	output := renderProgress(resp, 2*time.Second)
	assertNotContains(t, output, fixtureBackendEngine, "progress output")
	assertContains(t, output, "Processing audio", "progress output")
}

func TestJobJSONDoesNotEchoUnexpectedStatus(t *testing.T) {
	apiServer := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"status":  fixtureBackendEngine,
			"job_id":  "public-output-unknown-status-job",
		})
	}))
	home := t.TempDir()
	env := append(envForTest(home, apiServer, "ttsb_test_key"), "TTSBUDDY_TEST_FAKE_WEB_ARTICLE=1")
	for _, command := range [][]string{
		{"status", "public-output-unknown-status-job", "--json"},
		{"speak", "sample", "--json"},
		{"web", "https://example.com/article", "--json"},
	} {
		result := runCLI(t, env, command...)
		assertExitCode(t, result, 1)
		assertValidJSON(t, result.Stdout)
		assertNotContains(t, result.Stdout+result.Stderr, fixtureBackendEngine, "status error output")
		assertContains(t, result.Stdout, "unknown status returned by API", "status error output")
		assertContains(t, result.Stdout, "INVALID_RESPONSE", "status error output")
	}
}

func assertPublicRuntimeFieldsAbsent(t *testing.T, output string) {
	t.Helper()
	for _, hidden := range []string{
		fixtureBackendEngine,
		fixtureBackendVoice,
		fixtureBackendVersion,
		"effective_engine",
		"native_voice",
		"model_revision",
	} {
		assertNotContains(t, output, hidden, "public output")
	}
}

func apiServerURL(r *http.Request) string {
	return "http://" + r.Host
}
