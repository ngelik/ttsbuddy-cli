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
