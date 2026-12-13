package cmd

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

func TestVoicesCurated(t *testing.T) {
	r := runCLI(t, nil, "voices", "--offline")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "st_m1", "stdout")
	assertContains(t, r.Stdout, "voice:en-us-heart", "stdout")
	assertContains(t, r.Stdout, "voice:en-gb-emma", "stdout")
}

func TestVoicesCuratedShowsLocalizedStyleNames(t *testing.T) {
	r := runCLI(t, nil, "voices", "--offline")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "st_f1", "stdout")
	assertContains(t, r.Stdout, "Eliška", "stdout")
	assertContains(t, r.Stdout, "Софія", "stdout")
	assertContains(t, r.Stdout, "Liam", "stdout")
	assertNotContains(t, r.Stdout, "\tF1\t", "stdout")
	assertNotContains(t, r.Stdout, "\tM1\t", "stdout")
}

func TestVoicesJSON(t *testing.T) {
	r := runCLI(t, nil, "voices", "--offline", "--json")
	assertExitCode(t, r, 0)
	assertValidJSON(t, r.Stdout)
	assertContains(t, r.Stdout, "st_m1", "stdout")
	assertContains(t, r.Stdout, "voice:en-us-heart", "stdout")
}

func TestVoicesOfflineNoBrokenConfig(t *testing.T) {
	r := runCLI(t, []string{"HOME=/nonexistent"}, "voices", "--offline")
	assertExitCode(t, r, 0)
	assertContains(t, r.Stdout, "st_m1", "stdout")
	assertContains(t, r.Stdout, "voice:en-us-heart", "stdout")
}

func TestVoicesAllUnavailableDoesNotGuessTheEnglishCatalog(t *testing.T) {
	r := runCLI(t, []string{"HOME=/nonexistent", "TTSBUDDY_TTS_API_BASE_URL=http://127.0.0.1:1"}, "voices", "--all", "--json")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stdout, "CATALOG_UNAVAILABLE", "stdout")
	assertNotContains(t, r.Stdout, "voice:en-us-heart", "stdout")
}

func TestVoicesFilterByLanguageAndEngine(t *testing.T) {
	r := runCLI(t, nil, "voices", "--offline", "--language", "uk", "--engine", "hosted", "--json")
	assertExitCode(t, r, 0)
	var voices []api.Voice
	if err := json.Unmarshal([]byte(r.Stdout), &voices); err != nil {
		t.Fatalf("decode filtered voices: %v", err)
	}
	if len(voices) != 10 {
		t.Fatalf("Ukrainian hosted filter returned %d voices, want 10", len(voices))
	}
	for _, voice := range voices {
		if voice.LanguageCode != "uk" || voice.Engine != "hosted" {
			t.Fatalf("unexpected filtered voice: %+v", voice)
		}
	}
}

func TestVoicesRecommendedReturnsOneValidPair(t *testing.T) {
	r := runCLI(t, nil, "voices", "--offline", "--language", "en", "--engine", "hosted", "--recommended", "--json")
	assertExitCode(t, r, 0)
	var voices []api.Voice
	if err := json.Unmarshal([]byte(r.Stdout), &voices); err != nil {
		t.Fatalf("decode recommended voices: %v", err)
	}
	if len(voices) != 1 {
		t.Fatalf("recommended output returned %d voices, want 1", len(voices))
	}
	voice := voices[0]
	if voice.ID != "voice:en-us-heart" || voice.LanguageCode != "en" || voice.Engine != "hosted" {
		t.Fatalf("recommended voice = %+v, want voice:en-us-heart/en/hosted", voice)
	}
	if voice.MinSpeed == nil || *voice.MinSpeed != api.AcceptedSpeedMin ||
		voice.MaxSpeed == nil || *voice.MaxSpeed != api.AcceptedSpeedMax ||
		voice.RecommendedSpeed == nil || *voice.RecommendedSpeed != api.RecommendedSpeed {
		t.Fatalf("recommended voice has invalid speed metadata: %+v", voice)
	}
}

func TestVoicesUnsupportedFilterReturnsEmptyArray(t *testing.T) {
	r := runCLI(t, nil, "voices", "--offline", "--language", "zz", "--json")
	assertExitCode(t, r, 0)
	if r.Stdout != "[]\n" {
		t.Fatalf("unsupported filter output = %q, want empty JSON array", r.Stdout)
	}
	if r.Stderr != "" {
		t.Fatalf("JSON empty result should not add diagnostics, got %q", r.Stderr)
	}
}

func TestVoicesAllRejectsPartialResponse(t *testing.T) {
	srv := startMockAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"code":"st_m1","engine":"hosted","language_code":"en","supported_language_codes":["en","fr"]}]`))
	}))
	r := runCLI(t, []string{"TTSBUDDY_TTS_API_BASE_URL=" + srv}, "voices", "--all", "--json")
	assertExitCode(t, r, 1)
	assertContains(t, r.Stdout, "CATALOG_UNAVAILABLE", "stdout")
}
