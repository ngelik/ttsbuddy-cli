package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublicTTSResponseHidesBackendRuntimeDetailsWithoutMutatingDecodedResponse(t *testing.T) {
	const signedAudioURL = "https://storage.example.test/audio.mp3?signature=fixture-signature"
	response := &TTSResponse{
		Success:  true,
		Status:   "completed",
		JobID:    "job-fixture",
		AudioURL: signedAudioURL,
		Audio: &AudioInfo{
			Format:          "mp3",
			Voice:           "provider:af_heart",
			Speed:           1.1,
			EffectiveEngine: "backend-engine-fixture-secret",
			NativeVoice:     "backend-native-voice-fixture-secret",
			ModelRevision:   "backend-revision-fixture-secret",
		},
		Progress: &Progress{Phase: "processing", Message: "backend-engine-fixture-secret"},
	}

	public := PublicTTSResponse(response)
	if public == response || public.Audio == response.Audio {
		t.Fatal("public projection must copy the response and its audio metadata")
	}
	if response.Audio.EffectiveEngine == "" || response.Audio.NativeVoice == "" || response.Audio.ModelRevision == "" {
		t.Fatal("public projection mutated the decoded response")
	}
	if response.Progress.Message != "backend-engine-fixture-secret" {
		t.Fatal("public projection mutated the decoded progress message")
	}

	encoded, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	serialized := string(encoded)
	for _, hidden := range []string{
		"backend-engine-fixture-secret",
		"backend-native-voice-fixture-secret",
		"backend-revision-fixture-secret",
		"effective_engine",
		"native_voice",
		"model_revision",
	} {
		if strings.Contains(serialized, hidden) {
			t.Errorf("public JSON contains backend detail %q: %s", hidden, serialized)
		}
	}
	if !strings.Contains(serialized, signedAudioURL) {
		t.Errorf("public projection changed signed audio URL: %s", serialized)
	}
	if !strings.Contains(serialized, `"message":"Processing audio"`) {
		t.Errorf("public projection should replace provider progress with a safe label: %s", serialized)
	}
	if !strings.Contains(serialized, `"voice":"voice:en-us-heart"`) {
		t.Errorf("public projection did not map the provider voice to its public ID: %s", serialized)
	}
}

func TestPublicTTSResponseNil(t *testing.T) {
	if PublicTTSResponse(nil) != nil {
		t.Fatal("nil response should remain nil")
	}
}

func TestPublicVoiceIDForHistoricalRecordings(t *testing.T) {
	for input, want := range map[string]string{
		"retired:default":       "unknown",
		"voice:retired:speaker": "unknown",
		"voice:no-no-hanne":     "voice:no-no-hanne",
		"st_m1":                 "st_m1",
		"":                      "",
		"custom":                "custom",
	} {
		response := &TTSResponse{Audio: &AudioInfo{Voice: input}}
		if got := PublicTTSResponse(response).Audio.Voice; got != want || response.Audio.Voice != input {
			t.Errorf("voice %q displayed as %q, want %q without mutating original", input, got, want)
		}
	}
}
