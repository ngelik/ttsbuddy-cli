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
	baseCatalog := mustSyntheticHostedCatalog(t)
	for _, tc := range []struct {
		mode            api.EnglishMode
		voice, language string
		defaulted       bool
		want            string
	}{
		{api.EnglishLegacy, "voice:en-us-heart", "en", true, ""},
		{api.EnglishLegacy, "st_f4", "en-us", false, ""},
		{api.EnglishLegacy, "voice:en-us-heart", "en", false, ""},
		{api.EnglishNamed, "voice:en-us-heart", "en", true, "hosted:af_heart"},
		{api.EnglishNamed, "voice:en-gb-emma", "en-gb", false, "hosted:bf_emma"},
		{api.EnglishNamed, "hosted:af_heart", "en", false, "hosted:af_heart"},
		{api.EnglishNamed, "invalid:af_heart", "en", false, ""},
		{api.EnglishNamed, "invalid:bf_emma", "en-gb", false, ""},
		{api.EnglishNamed, "st_m1", "en", false, ""},
		{api.EnglishPaused, "st_m1", "en", false, ""},
		{api.EnglishPaused, "voice:en-us-heart", "en", true, ""},
		{"", "st_m1", "en", false, ""},
		{"", "voice:en-us-heart", "en", true, ""},
	} {
		liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
			if tc.mode == "" {
				return nil, errors.New("catalog unavailable")
			}
			copy := *baseCatalog
			copy.English = tc.mode
			return &copy, nil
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
	catalog := mustSyntheticHostedCatalog(t)
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		return catalog, nil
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
	catalog := mustSyntheticHostedCatalog(t)
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		return catalog, nil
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
		if voice.LanguageCode != "it" && (voice.LanguageCode != "en" || !api.IsEnglishVoice(voice.ID)) {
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
