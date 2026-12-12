package api

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
)

var catalogLanguageCode = regexp.MustCompile(`^[a-z]{2}$`)

type EnglishMode string

const (
	EnglishNano       EnglishMode = "nano"
	EnglishSupertonic EnglishMode = "supertonic"
	EnglishPaused     EnglishMode = "paused"
)

type HostedCatalog struct {
	English          EnglishMode
	Voices           []Voice
	LanguageDefaults map[string]Voice
}

// The runner publishes a complete inventory. A partial transition must never
// authorize an English job, so classify only the three supported inventories.
func parseHostedCatalog(raw json.RawMessage) (*HostedCatalog, error) {
	var envelope struct {
		Voices           json.RawMessage  `json:"voices"`
		Total            *int             `json:"total_count"`
		LanguageDefaults map[string]Voice `json:"language_defaults"`
	}
	rows := raw
	if json.Unmarshal(raw, &envelope) == nil {
		rows = envelope.Voices
	}
	var providers []struct {
		Code      string   `json:"code"`
		ID        string   `json:"id"`
		VoiceID   string   `json:"voice_id"`
		Engine    string   `json:"engine"`
		Language  string   `json:"language_code"`
		Languages []string `json:"supported_language_codes"`
	}
	invalid := errors.New("provider voice inventory is incomplete or inconsistent")
	if err := json.Unmarshal(rows, &providers); err != nil || (envelope.Total != nil && *envelope.Total != len(providers)) {
		return nil, invalid
	}
	seen := map[string]bool{}
	nano, styles, englishStyles := 0, 0, 0
	var legacy []Voice
	for _, p := range providers {
		id := p.Code
		if id == "" {
			id = p.VoiceID
		}
		if id == "" {
			id = p.ID
		}
		if id == "" || id != CanonicalVoiceID(id) || seen[id] || (p.ID != "" && p.ID != id) || (p.VoiceID != "" && p.VoiceID != id) {
			return nil, invalid
		}
		seen[id] = true
		langs := p.Languages
		if len(langs) == 0 {
			langs = []string{p.Language}
		}
		if _, isNano := nanoVoices[id]; isNano {
			if p.Engine != "nano" || p.Language != "en" || len(langs) != 1 || langs[0] != "en" {
				return nil, invalid
			}
			nano++
			continue
		}
		if p.Engine != supertonicEngine || canonicalSupertonicVoiceID(id) == "" {
			return nil, invalid
		}
		members := map[string]bool{}
		for _, lang := range langs {
			if lang != strings.TrimSpace(strings.ToLower(lang)) || !IsRetainedLanguageCode(lang) || members[lang] {
				return nil, invalid
			}
			members[lang] = true
		}
		if !members[p.Language] {
			return nil, invalid
		}
		for _, lang := range supertonicLanguageCodes {
			if !members[lang] {
				return nil, invalid
			}
		}
		styles++
		if members["en"] {
			englishStyles++
			legacy = append(legacy, legacyEnglishStyle(id))
		}
	}
	if styles != 10 {
		return nil, invalid
	}
	var mode EnglishMode
	switch {
	case nano == len(nanoVoices) && englishStyles == 0:
		mode = EnglishNano
	case nano == 0 && englishStyles == 10:
		mode = EnglishSupertonic
	case nano == 0 && englishStyles == 0:
		mode = EnglishPaused
	default:
		return nil, invalid
	}
	voices, err := parseVoiceResponse(rows)
	if err != nil {
		return nil, err
	}
	voices = append(voices, legacy...)
	var defaults map[string]Voice
	if envelope.LanguageDefaults != nil {
		defaults = make(map[string]Voice)
	}
	for lang, v := range envelope.LanguageDefaults {
		// Allow a future engine to coexist with a client that does not support it.
		if v.Engine != "phonon" {
			continue
		}
		if v.ID != PhononDefault || !catalogLanguageCode.MatchString(lang) || lang == "en" ||
			(v.LanguageCode != "" && v.LanguageCode != lang) || strings.TrimSpace(v.Name) == "" ||
			v.MinSpeed == nil || v.MaxSpeed == nil || v.RecommendedSpeed == nil {
			return nil, invalid
		}
		// The hosted API may also advertise speeds outside the public CLI range.
		minimum, maximum := math.Max(AcceptedSpeedMin, *v.MinSpeed), math.Min(AcceptedSpeedMax, *v.MaxSpeed)
		if *v.MinSpeed <= 0 || *v.RecommendedSpeed < minimum || *v.RecommendedSpeed > maximum {
			return nil, invalid
		}
		v.MinSpeed, v.MaxSpeed = &minimum, &maximum
		v.LanguageCode, v.Language = lang, languageName(lang)
		if lang == "no" {
			v.Language = "Norwegian"
		}
		defaults[lang] = v
		voices = append(voices, v)
	}
	return &HostedCatalog{English: mode, Voices: voices, LanguageDefaults: defaults}, nil
}

func legacyEnglishStyle(id string) Voice {
	names := []string{"Liam", "Noah", "Ethan", "James", "Lucas"}
	gender := "Male"
	if strings.HasPrefix(id, "st_f") {
		gender = "Female"
		names = []string{"Ava", "Emma", "Mia", "Grace", "Lily"}
	}
	return withVoiceCapabilities(Voice{ID: id, Name: names[id[4]-'1'], Gender: gender,
		Engine: supertonicEngine, LanguageCode: "en", Language: "American English"})
}
