package api

import (
	"encoding/json"
	"testing"
)

func TestVoiceCapabilitiesUseServiceSpeedContract(t *testing.T) {
	for _, voice := range CuratedVoices() {
		if voice.MinSpeed == nil || *voice.MinSpeed != AcceptedSpeedMin {
			t.Fatalf("%s min speed = %v, want %v", voice.ID, voice.MinSpeed, AcceptedSpeedMin)
		}
		if voice.MaxSpeed == nil || *voice.MaxSpeed != AcceptedSpeedMax {
			t.Fatalf("%s max speed = %v, want %v", voice.ID, voice.MaxSpeed, AcceptedSpeedMax)
		}
		if voice.RecommendedSpeed == nil || *voice.RecommendedSpeed != RecommendedSpeed {
			t.Fatalf("%s recommended speed = %v, want %v", voice.ID, voice.RecommendedSpeed, RecommendedSpeed)
		}
	}
}

func TestFilterVoicesNormalizesFiltersAndKeepsEmptyMatchesEmpty(t *testing.T) {
	voices := CuratedVoices()

	filtered := FilterVoices(voices, " FR ", " SUPER TONIC ")
	if len(filtered) != 0 {
		t.Fatalf("unsupported engine spelling should not match, got %d voices", len(filtered))
	}

	filtered = FilterVoices(voices, " FR ", " SUPERtonic ")
	if len(filtered) != 10 {
		t.Fatalf("French Supertonic filter returned %d voices, want 10", len(filtered))
	}
	for _, voice := range filtered {
		if voice.LanguageCode != "fr" || voice.Engine != supertonicEngine {
			t.Fatalf("unexpected filtered voice: %+v", voice)
		}
	}

	if got := FilterVoices(voices, "zh", ""); len(got) != 0 {
		t.Fatalf("unsupported language should produce no matches, got %d", len(got))
	}

	if got := FilterVoices(voices, "zz", ""); len(got) != 0 {
		t.Fatalf("unsupported language should produce no matches, got %d", len(got))
	}
}

func TestRecommendedVoiceChoosesSupportedPairWithinFilter(t *testing.T) {
	voices := FilterVoices(CuratedVoices(), "en", "nano")
	recommended, ok := RecommendedVoice(voices)
	if !ok {
		t.Fatal("expected a recommendation")
	}
	if recommended.ID != "nano:af_heart" || recommended.LanguageCode != "en" || recommended.Engine != "nano" {
		t.Fatalf("recommended voice = %+v, want nano:af_heart/en/nano", recommended)
	}

	if _, ok := RecommendedVoice(nil); ok {
		t.Fatal("empty catalog should not produce a recommendation")
	}
}

func TestCuratedVoices(t *testing.T) {
	voices := CuratedVoices()
	if len(voices) < 300 {
		t.Errorf("expected curated voices to include Supertonic language modes, got %d", len(voices))
	}
	for i, v := range voices {
		if v.ID == "" {
			t.Errorf("voice[%d] has empty ID", i)
		}
		if v.Name == "" {
			t.Errorf("voice[%d] (%s) has empty Name", i, v.ID)
		}
		if v.Gender == "" {
			t.Errorf("voice[%d] (%s) has empty Gender", i, v.ID)
		}
		if v.Language == "" {
			t.Errorf("voice[%d] (%s) has empty Language", i, v.ID)
		}
	}
	if len(voices) != 328 {
		t.Fatalf("curated catalog contains %d rows, want 328 retained pairs", len(voices))
	}
	if len(FilterVoices(voices, "en", "nano")) != 28 || len(FilterVoices(voices, "en-US", "nano")) != 20 || len(FilterVoices(voices, "en-GB", "nano")) != 8 {
		t.Fatal("incomplete Nano speaker inventory")
	}
	for _, v := range FilterVoices(voices, "en", "nano") {
		if v.PreviewURL == "" || v.Accent == "" {
			t.Fatalf("missing Nano metadata: %+v", v)
		}
	}
	foundFrenchM1 := false
	foundKoreanF1 := false
	for _, v := range voices {
		if v.ID == "st_m1" && v.Name == "Louis" && v.Language == "French" && v.LanguageCode == "fr" {
			foundFrenchM1 = true
		}
		if v.ID == "st_f1" && v.Name == "서연" && v.Language == "Korean" && v.LanguageCode == "ko" {
			foundKoreanF1 = true
		}
	}
	if !foundFrenchM1 {
		t.Error("curated voices should include the st_m1 French mode named Louis")
	}
	if !foundKoreanF1 {
		t.Error("curated voices should include the st_f1 Korean mode named 서연")
	}
}

func TestRetainedVoicesFiltersMixedAndContradictoryRows(t *testing.T) {
	voices := RetainedVoices([]Voice{
		{ID: "af_heart", LanguageCode: "a", Engine: "kokoro"},
		{ID: "st_m1", LanguageCode: "en", Engine: "kokoro"},
		{ID: "st_m2", LanguageCode: "zh", Engine: "supertonic"},
		{ID: "m1", LanguageCode: "fr", Engine: "supertonic"},
	})
	if len(voices) != 1 || voices[0].ID != "st_m1" || voices[0].LanguageCode != "fr" {
		t.Fatalf("retained voice rows = %+v, want only canonical st_m1/fr", voices)
	}
}

func TestParseVoiceResponseArray(t *testing.T) {
	raw := json.RawMessage(`[
		{"id":"nano:bf_emma","name":"Emma","gender":"Female","language":"British English","language_code":"en","engine":"nano"},
		{"id":"st_f2","name":"F2","gender":"Female","language":"French","language_code":"fr","engine":"supertonic"}
	]`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(voices) != 2 || voices[0].ID != "nano:bf_emma" || voices[1].ID != "st_f2" {
		t.Fatalf("expected two retained voices, got %+v", voices)
	}
	if voices[0].Engine != "nano" || voices[0].MinSpeed == nil || *voices[0].MinSpeed != AcceptedSpeedMin {
		t.Errorf("missing current engine or speed metadata: %+v", voices[0])
	}
}

func TestParseVoiceResponseDropsUnknownEngineAndRetiredRows(t *testing.T) {
	raw := json.RawMessage(`[
		{"id":"st_m1","name":"M1","gender":"Male","language_code":"en","engine":"phonon"},
		{"id":"af_heart","name":"Heart","gender":"Female","language_code":"en","engine":"kokoro"}
	]`)
	if _, err := parseVoiceResponse(raw); err == nil {
		t.Fatal("catalog with no retained voices should return an error")
	}
}

func TestParseVoiceResponseCanonicalAliasesAndContradictions(t *testing.T) {
	raw := json.RawMessage(`[
		{"voice_id":"st_m1","code":"M1","id":"m1","name":"M1","gender":"Male","language_code":"fr","engine":"supertonic"},
		{"voice_id":"st_m1","code":"st_m2","name":"conflict","language_code":"fr","engine":"supertonic"},
		{"voice_id":"st_m1","name":"wrong engine","language_code":"fr","engine":"kokoro"}
	]`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(voices) != 1 || voices[0].ID != "st_m1" || voices[0].LanguageCode != "fr" {
		t.Fatalf("only the consistent retained alias row should remain, got %+v", voices)
	}
}

func TestParseVoiceResponseWrapperAndExtraFields(t *testing.T) {
	raw := json.RawMessage(`{"voices":[{"id":"st_m1","name":"M1","gender":"Male","language_code":"de","engine":"supertonic","unknown_field":42,"nested":{"a":1}}]}`)
	voices, err := parseVoiceResponse(raw)
	if err != nil || len(voices) != 1 || voices[0].ID != "st_m1" {
		t.Fatalf("wrapper/extra fields should parse retained row: voices=%+v err=%v", voices, err)
	}
}

func TestParseVoiceResponseExpandsOnlyCanonicalSupportedLanguages(t *testing.T) {
	raw := json.RawMessage(`{"voices":[{"code":"st_m1","name":"M1","gender":"Male","language":"Multilingual","language_code":"en","engine":"supertonic","supported_language_codes":["en","fr","en","zh","na"]}]}`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(voices) != 1 || voices[0].LanguageCode != "fr" {
		t.Fatalf("unsupported or duplicate language modes survived: %+v", voices)
	}
}

func TestParseVoiceResponseCanonicalizesShortAlias(t *testing.T) {
	raw := json.RawMessage(`{"voices":[{"voice_id":"st_f1","code":"F1","name":"F1","gender":"Female","language_code":"en","engine":"supertonic","supported_language_codes":["en","fr"]}]}`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(voices) != 1 || voices[0].ID != "st_f1" || voices[0].Name != "Camille" {
		t.Fatalf("short alias was not normalized to retained display names: %+v", voices)
	}
}

func TestRetainedSelectionValidation(t *testing.T) {
	if !IsRetainedLanguageCode(" FR ") || IsRetainedLanguageCode("zh") || IsRetainedLanguageCode("na") {
		t.Fatal("language validation should normalize retained codes and reject unsupported codes")
	}
	if !IsRetainedVoiceLanguagePair("M1", "FR") || !IsRetainedVoiceLanguagePair("nano:am_liam", "en") || IsRetainedVoiceLanguagePair("st_m1", "en") {
		t.Fatal("current canonical IDs and aliases should validate")
	}
	if IsRetainedVoiceLanguagePair("af_heart", "en") || IsRetainedVoiceLanguagePair("unknown", "en") {
		t.Fatal("retired and unknown voice IDs should not validate")
	}
	if got := CanonicalVoiceID(" M1 "); got != "st_m1" {
		t.Fatalf("canonical alias = %q, want st_m1", got)
	}
	if got := CanonicalRetainedLanguageCode("nano:af_heart", " EN-US "); got != "en" {
		t.Fatalf("en-US alias = %q, want en", got)
	}
	for _, tc := range []struct{ voice, language string }{{"st_m1", "en-GB"}, {"bf_emma", "en-US"}, {"st_m1", "zh"}} {
		if got := CanonicalRetainedLanguageCode(tc.voice, tc.language); got == "en" {
			t.Fatalf("unexpected alias normalization for %s/%s", tc.voice, tc.language)
		}
	}
}

func TestParseVoiceResponseEmptyArray(t *testing.T) {
	raw := json.RawMessage(`[]`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("empty array should be valid: %v", err)
	}
	if len(voices) != 0 {
		t.Errorf("expected 0 voices from empty array, got %d", len(voices))
	}
}

func TestParseVoiceResponseJunkArray(t *testing.T) {
	// Non-empty array with no valid voice IDs should error
	raw := json.RawMessage(`[{"x": 1}, {"y": "hello"}]`)
	_, err := parseVoiceResponse(raw)
	if err == nil {
		t.Error("junk non-empty array should return error")
	}
}

func TestParseVoiceResponseExtraFields(t *testing.T) {
	raw := json.RawMessage(`[{"id": "st_m1", "name": "M1", "language_code": "fr", "engine": "supertonic", "unknown_field": 42, "nested": {"a": 1}}]`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("should tolerate extra fields: %v", err)
	}
	if len(voices) != 1 || voices[0].ID != "st_m1" {
		t.Errorf("expected st_m1, got %+v", voices)
	}
}

func TestParseVoiceResponseExpandsSupertonicLanguageModes(t *testing.T) {
	raw := json.RawMessage(`{"voices":[{"code":"st_m1","name":"M1","gender":"male","language":"Multilingual","language_code":"en","engine":"supertonic","supported_language_codes":["en","fr","de","na","zh"]}]}`)
	voices, err := parseVoiceResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(voices) != 2 {
		t.Fatalf("expected exactly two canonical language modes, got %+v", voices)
	}
	assertVoiceMode := func(name, language, languageCode string) {
		t.Helper()
		for _, voice := range voices {
			if voice.ID == "st_m1" && voice.Name == name && voice.Language == language && voice.LanguageCode == languageCode {
				return
			}
		}
		t.Fatalf("missing voice mode name=%s language=%s code=%s in %+v", name, language, languageCode, voices)
	}
	assertVoiceMode("Louis", "French", "fr")
	assertVoiceMode("Noah", "German", "de")
	for _, voice := range voices {
		if voice.LanguageCode == "na" || voice.LanguageCode == "zh" || voice.Language == "Multilingual" {
			t.Fatalf("unsupported language mode survived: %+v", voice)
		}
	}
}

func TestParseVoiceResponseBadJSON(t *testing.T) {
	raw := json.RawMessage(`not json at all`)
	_, err := parseVoiceResponse(raw)
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestNanoLiveCatalogMetadataAndLocaleValidation(t *testing.T) {
	raw := json.RawMessage(`{"voices":[{"code":"nano:bf_emma","engine":"nano","language_code":"en","preview_url":"https://example.com/emma.mp3"},{"code":"nano:bf_emma","engine":"supertonic","language_code":"en"},{"code":"nano:am_liam","engine":"nano","language_code":"de"}]}`)
	rows, err := parseVoiceResponse(raw)
	if err != nil || len(rows) != 1 || rows[0].ID != "nano:bf_emma" || rows[0].PreviewURL != "https://example.com/emma.mp3" {
		t.Fatalf("unexpected catalog %v %v", rows, err)
	}
	for _, tc := range []struct {
		v, lang string
		ok      bool
	}{{"nano:bf_emma", "en-GB", true}, {"nano:bf_emma", "en-US", false}, {"nano:bf_emma", "fr", false}, {"nano:af_heart", "en-US", true}, {"nano:bf_fake", "en", false}, {"M1+a", "fr", true}} {
		if IsRetainedVoiceLanguagePair(tc.v, tc.lang) != tc.ok {
			t.Errorf("wrong admission for %s/%s", tc.v, tc.lang)
		}
	}
}

func TestHostedCatalogRequiresCompleteEnglishRolloutStates(t *testing.T) {
	type row struct {
		Code      string   `json:"code"`
		Engine    string   `json:"engine"`
		Language  string   `json:"language_code"`
		Languages []string `json:"supported_language_codes"`
	}
	var paused, legacy, nano []row
	for _, v := range CuratedVoices() {
		if v.Engine == "nano" {
			nano = append(nano, row{v.ID, v.Engine, "en", []string{"en"}})
		} else if v.LanguageCode == "fr" {
			paused = append(paused, row{v.ID, v.Engine, "fr", supertonicLanguageCodes})
			legacy = append(legacy, row{v.ID, v.Engine, "en", append([]string{"en"}, supertonicLanguageCodes...)})
		}
	}
	for _, tc := range []struct {
		name    string
		rows    []row
		mode    EnglishMode
		english int
	}{
		{"canonical", append(append([]row{}, paused...), nano...), EnglishNano, 28},
		{"previous", legacy, EnglishSupertonic, 10}, {"paused", paused, EnglishPaused, 0},
		{"mixed", append(append([]row{}, legacy...), nano...), "", 0}, {"partial", nano[:10], "", 0},
		{"duplicate", append(append([]row{}, legacy...), legacy[0]), "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.rows)
			if err != nil {
				t.Fatal(err)
			}
			catalog, err := parseHostedCatalog(raw)
			if tc.mode == "" {
				if err == nil {
					t.Fatal("ambiguous catalog was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := len(FilterVoices(catalog.Voices, "en", "")); got != tc.english || catalog.English != tc.mode {
				t.Fatalf("inventory %s %d", catalog.English, got)
			}
		})
	}
}

func TestHostedCatalogPhononDefaultsExtendLegacyStyles(t *testing.T) {
	var rows []map[string]any
	for _, v := range CuratedVoices() {
		if v.Engine == "nano" {
			rows = append(rows, map[string]any{"code": v.ID, "language_code": "en", "engine": "nano"})
			continue
		}
		if v.LanguageCode == "fr" {
			rows = append(rows, map[string]any{"code": v.ID, "engine": supertonicEngine, "language_code": "fr", "supported_language_codes": supertonicLanguageCodes})
		}
	}
	rawDefault := map[string]any{"id": PhononDefault, "name": "Phonon", "engine": "phonon", "min_speed": 0.7, "max_speed": 2.0, "recommended_speed": 1.2}
	for _, tc := range []struct {
		lang string
		ok   bool
	}{{"it", true}, {"no", true}, {"en", false}, {"it-IT", false}} {
		raw, err := json.Marshal(map[string]any{"voices": rows, "total_count": len(rows), "language_defaults": map[string]any{tc.lang: rawDefault}})
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := parseHostedCatalog(raw)
		if !tc.ok {
			if err == nil {
				t.Fatalf("accepted %s", tc.lang)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		v, ok := RecommendedVoice(FilterVoices(catalog.Voices, tc.lang, ""))
		if !ok || v.ID != PhononDefault || v.LanguageCode != tc.lang || v.MaxSpeed == nil || *v.MaxSpeed != AcceptedSpeedMax ||
			len(FilterVoices(catalog.Voices, "", "nano")) != 28 || len(FilterVoices(catalog.Voices, "", "supertonic")) != 300 {
			t.Fatalf("wrong catalog for %s, voice=%+v", tc.lang, v)
		}
	}
}
