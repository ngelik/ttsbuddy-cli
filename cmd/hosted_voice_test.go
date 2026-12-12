package cmd

import (
	"context"
	"errors"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

func TestEnglishSubmissionUsesOnlyTheDeployedInventory(t *testing.T) {
	original := liveCatalog
	t.Cleanup(func() { liveCatalog = original })
	for _, tc := range []struct {
		mode            api.EnglishMode
		voice, language string
		defaulted       bool
		want            string
	}{
		{api.EnglishSupertonic, "nano:af_heart", "en", true, ""},
		{api.EnglishSupertonic, "st_f4", "en-us", false, ""},
		{api.EnglishSupertonic, "nano:af_heart", "en", false, ""},
		{api.EnglishNano, "nano:af_heart", "en", true, "nano:af_heart"},
		{api.EnglishNano, "nano:bf_emma", "en-gb", false, "nano:bf_emma"},
		{api.EnglishNano, "st_m1", "en", false, ""},
		{api.EnglishPaused, "st_m1", "en", false, ""},
		{api.EnglishPaused, "nano:af_heart", "en", true, ""},
		{"", "st_m1", "en", false, ""},
		{"", "nano:af_heart", "en", true, ""},
	} {
		liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
			if tc.mode == "" {
				return nil, errors.New("catalog unavailable")
			}
			return &api.HostedCatalog{English: tc.mode, Voices: api.CuratedVoices()}, nil
		}
		got, lang, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, tc.voice, tc.language, 1, tc.defaulted)
		if got != tc.want || (err != nil) != (tc.want == "") || (err == nil && lang != "en") {
			t.Errorf("mode=%q voice=%q language=%q implicit=%v yielded %q/%q, %v", tc.mode, tc.voice, tc.language, tc.defaulted, got, lang, err)
		}
	}
}

func TestMultilingualSubmissionUsesExactNamedPairsAndRouteDefaults(t *testing.T) {
	previous := liveCatalog
	t.Cleanup(func() { liveCatalog = previous })
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		return &api.HostedCatalog{English: api.EnglishNano, Voices: api.CuratedVoices()}, nil
	}
	for _, tc := range []struct {
		lang, voice string
		implicit    bool
		want        string
		ok          bool
	}{
		{"it", "", true, "", true}, {"it", "voice:it-it-giulia", false, "voice:it-it-giulia", true},
		{"it-IT", "voice:it-it-matteo", false, "voice:it-it-matteo", true},
		{"es-MX", "voice:es-mx-lalo", false, "voice:es-mx-lalo", true},
		{"es-ES", "", true, "", true}, {"es-MX", "", true, "", true},
		{"es-MX", "voice:es-es-noa", false, "", false}, {"no", "st_m1", false, "", false},
		{"uk", "", true, "", true}, {"en", "", true, "", false},
	} {
		got, lang, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, tc.voice, tc.lang, 1.2, tc.implicit)
		if (err == nil) != tc.ok || got != tc.want || tc.ok && lang == "" {
			t.Errorf("%+v -> %q/%q %v", tc, got, lang, err)
		}
	}
}

func TestMultilingualDefaultBeforeCatalogExtension(t *testing.T) {
	previous := liveCatalog
	t.Cleanup(func() { liveCatalog = previous })
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		return &api.HostedCatalog{English: api.EnglishNano, Voices: api.CuratedVoices()}, nil
	}
	selected, lang, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, "st_m1", "it", 1.2, true)
	if err != nil || selected != "" || lang != "it" {
		t.Fatalf("route-selected default: %q/%q %v", selected, lang, err)
	}
}

func TestSubmissionValidationUsesActiveFallbackPolicyCatalog(t *testing.T) {
	previous := liveCatalog
	t.Cleanup(func() { liveCatalog = previous })
	fallback := api.HostedCatalog{English: api.EnglishPaused}
	for _, voice := range api.CuratedVoices() {
		if voice.LanguageCode != "it" && (voice.LanguageCode != "en" || voice.Engine != "nano") {
			fallback.Voices = append(fallback.Voices, voice)
		}
	}
	for _, style := range []string{"st_m1", "st_m2", "st_m3", "st_m4", "st_m5", "st_f1", "st_f2", "st_f3", "st_f4", "st_f5"} {
		fallback.Voices = append(fallback.Voices, api.Voice{
			ID: style, Name: style, Gender: "Female", Language: "Italian", LanguageCode: "it",
			LocaleCode: "it", Engine: "hosted",
		})
	}
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) { return &fallback, nil }

	for _, tc := range []struct {
		voice, language string
		want            string
		ok              bool
	}{
		{"st_f1", "it", "st_f1", true},
		{"st_f1", "it-IT", "st_f1", true},
		{"voice:it-it-giulia", "it", "", false},
		{"voice:es-es-noa", "es-MX", "", false},
	} {
		voice, language, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, tc.voice, tc.language, 1.2, false)
		if (err == nil) != tc.ok || voice != tc.want || tc.ok && language == "" {
			t.Errorf("fallback policy %+v -> %q/%q %v", tc, voice, language, err)
		}
	}
}
