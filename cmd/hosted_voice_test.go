package cmd

import (
	"context"
	"errors"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

func TestEnglishSubmissionUsesOnlyTheDeployedInventory(t *testing.T) {
	original := liveEnglishMode
	t.Cleanup(func() { liveEnglishMode = original })
	for _, tc := range []struct {
		mode            api.EnglishMode
		voice, language string
		defaulted       bool
		want            string
	}{
		{api.EnglishSupertonic, "nano:af_heart", "en", true, "st_m1"},
		{api.EnglishSupertonic, "st_f4", "en-us", false, "st_f4"},
		{api.EnglishSupertonic, "nano:af_heart", "en", false, ""},
		{api.EnglishNano, "nano:af_heart", "en", true, "nano:af_heart"},
		{api.EnglishNano, "nano:bf_emma", "en-gb", false, "nano:bf_emma"},
		{api.EnglishNano, "st_m1", "en", false, ""},
		{api.EnglishPaused, "st_m1", "en", false, ""},
		{api.EnglishPaused, "nano:af_heart", "en", true, ""},
		{"", "st_m1", "en", false, ""},
		{"", "nano:af_heart", "en", true, ""},
	} {
		liveEnglishMode = func(context.Context, string) (api.EnglishMode, error) {
			if tc.mode == "" {
				return "", errors.New("catalog unavailable")
			}
			return tc.mode, nil
		}
		got, lang, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, tc.voice, tc.language, 1, tc.defaulted)
		if got != tc.want || (err != nil) != (tc.want == "") || (err == nil && lang != "en") {
			t.Errorf("mode=%q voice=%q language=%q implicit=%v yielded %q/%q, %v", tc.mode, tc.voice, tc.language, tc.defaulted, got, lang, err)
		}
	}
}

func TestMultilingualSubmissionRespectsLanguageIntentAndNamedVoices(t *testing.T) {
	previous := liveCatalog
	t.Cleanup(func() { liveCatalog = previous })
	minSpeed, maxSpeed := 0.7, 1.5
	phonon := api.Voice{ID: api.PhononDefault, MinSpeed: &minSpeed, MaxSpeed: &maxSpeed}
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		return &api.HostedCatalog{English: api.EnglishNano, LanguageDefaults: map[string]api.Voice{"it": phonon, "no": phonon}}, nil
	}
	for _, test := range []struct {
		lang, voice string
		implicit    bool
		speed       float64
		want        string
		ok          bool
	}{
		{"it", "st_m1", true, 1.2, "", true}, {"no", "st_m1", true, 1.2, "", true}, {"uk", "st_m1", true, 1.2, "", true},
		{"it", "st_f2", false, 1.2, "st_f2", true}, {"no", "st_m1", false, 1.2, "", false},
		{"it", api.PhononDefault, false, 1.2, api.PhononDefault, true}, {"no", api.PhononDefault, false, 1.2, api.PhononDefault, true},
		{"uk", api.PhononDefault, false, 1.2, "", false}, {"en", api.PhononDefault, false, 1.2, "", false},
		{"it", api.PhononDefault, false, 0.5, "", false}, {"zz", "st_m1", true, 1.2, "", false},
	} {
		v, lang, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, test.voice, test.lang, test.speed, test.implicit)
		if (err == nil) != test.ok || v != test.want || test.ok && lang != test.lang {
			t.Errorf("%+v -> %q %q %v", test, v, lang, err)
		}
	}
}

func TestMultilingualDefaultBeforeCatalogExtension(t *testing.T) {
	previous := liveCatalog
	t.Cleanup(func() { liveCatalog = previous })
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		return &api.HostedCatalog{English: api.EnglishNano}, nil
	}
	selected, lang, err := resolveSubmissionVoice(context.Background(), &config.ResolvedConfig{}, "st_m1", "it", 1.2, true)
	if err != nil || selected != "st_m1" || lang != "it" {
		t.Fatalf("legacy request: %q/%q %v", selected, lang, err)
	}
}
