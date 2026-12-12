package api

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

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

// The neutral public catalog pins valid voice identities and language pairs.
// The runtime still chooses the active renderer from the server route policy.
//
//go:embed hosted_voice_catalog.json
var hostedVoiceCatalogJSON []byte

var hostedVoiceRows = func() []Voice {
	var rows []Voice
	if err := json.Unmarshal(hostedVoiceCatalogJSON, &rows); err != nil {
		panic(fmt.Sprintf("invalid embedded hosted voice catalog: %v", err))
	}
	return rows
}()

var hostedVoiceByIDMap = func() map[string]Voice {
	rows := make(map[string]Voice, len(hostedVoiceRows))
	for _, voice := range hostedVoiceRows {
		rows[voice.ID] = voice
	}
	return rows
}()

var hostedNamedVoiceByID = func() map[string]Voice {
	rows := make(map[string]Voice, 123)
	for _, voice := range hostedVoiceRows {
		if len(voice.ID) >= 6 && voice.ID[:6] == "voice:" {
			rows[voice.ID] = voice
		}
	}
	return rows
}()

func hostedVoiceByID(id string) (Voice, bool) {
	voice, ok := hostedVoiceByIDMap[id]
	return voice, ok
}

func canonicalHostedVoices() []Voice {
	voices := make([]Voice, 0, len(hostedVoiceRows))
	for _, voice := range hostedVoiceRows {
		voice.Engine = "hosted"
		voices = append(voices, withVoiceCapabilities(voice))
	}
	return voices
}

// parseHostedCatalog accepts only the complete neutral catalog. Older clients
// are served a negotiated legacy response at the API boundary.
func parseHostedCatalog(raw json.RawMessage) (*HostedCatalog, error) {
	var envelope struct {
		Voices           json.RawMessage  `json:"voices"`
		Total            *int             `json:"total_count"`
		LanguageDefaults map[string]Voice `json:"language_defaults"`
	}
	rows := raw
	isEnvelope := json.Unmarshal(raw, &envelope) == nil && len(envelope.Voices) > 0
	if isEnvelope {
		rows = envelope.Voices
	}
	var wireRows []map[string]json.RawMessage
	if err := json.Unmarshal(rows, &wireRows); err != nil || len(wireRows) == 0 {
		return nil, fmt.Errorf("hosted voice catalog is incomplete or inconsistent")
	}
	if envelope.Total != nil && *envelope.Total != len(wireRows) {
		return nil, fmt.Errorf("hosted voice catalog is incomplete or inconsistent")
	}
	voices := make([]Voice, 0, len(wireRows))
	seen := make(map[string]bool, len(wireRows))
	familyByLanguage := make(map[string]string)
	englishCount := 0
	for _, row := range wireRows {
		var code, legacyID, voiceID string
		_ = json.Unmarshal(row["code"], &code)
		_ = json.Unmarshal(row["id"], &legacyID)
		_ = json.Unmarshal(row["voice_id"], &voiceID)
		id := code
		if id == "" {
			id = voiceID
		}
		if id == "" {
			id = legacyID
		}
		if id == "" || id != CanonicalVoiceID(id) ||
			(code != "" && code != id) || (legacyID != "" && legacyID != id) || (voiceID != "" && voiceID != id) {
			return nil, fmt.Errorf("hosted voice catalog has a duplicate or inconsistent identity")
		}

		var voice Voice
		voice.ID = id
		_ = json.Unmarshal(row["name"], &voice.Name)
		_ = json.Unmarshal(row["gender"], &voice.Gender)
		_ = json.Unmarshal(row["language"], &voice.Language)
		_ = json.Unmarshal(row["language_code"], &voice.LanguageCode)
		_ = json.Unmarshal(row["locale_code"], &voice.LocaleCode)
		_ = json.Unmarshal(row["engine"], &voice.Engine)
		_ = json.Unmarshal(row["accent"], &voice.Accent)
		_ = json.Unmarshal(row["preview_url"], &voice.PreviewURL)
		_ = json.Unmarshal(row["is_premium"], &voice.IsPremium)
		voice.LanguageCode = strings.ToLower(strings.TrimSpace(voice.LanguageCode))
		voice.LocaleCode = strings.ToLower(strings.TrimSpace(voice.LocaleCode))
		if voice.LanguageCode == "" || voice.Name == "" || voice.Gender == "" {
			return nil, fmt.Errorf("hosted voice catalog contains an incomplete voice")
		}
		var supported []string
		if len(row["supported_language_codes"]) > 0 {
			_ = json.Unmarshal(row["supported_language_codes"], &supported)
		}
		if len(supported) > 0 && (len(supported) != 1 || strings.ToLower(strings.TrimSpace(supported[0])) != voice.LanguageCode) {
			return nil, fmt.Errorf("hosted voice catalog contains an unsupported language mapping")
		}
		pair := id + ":" + voice.LanguageCode
		if seen[pair] {
			return nil, fmt.Errorf("hosted voice catalog has a duplicate or inconsistent identity")
		}
		seen[pair] = true
		family := "named"
		if _, isNano := nanoVoices[id]; isNano {
			if voice.Engine != "nano" || voice.LanguageCode != "en" ||
				(voice.LocaleCode != "" && voice.LocaleCode != "en-us" && voice.LocaleCode != "en-gb") {
				return nil, fmt.Errorf("hosted English catalog is inconsistent")
			}
			family = "nano"
			englishCount++
		} else if voice.Engine != "hosted" {
			return nil, fmt.Errorf("hosted voice catalog contains unsupported metadata")
		} else if expected, named := hostedNamedVoiceByID[id]; named {
			if voice.LanguageCode != expected.LanguageCode || voice.LocaleCode != expected.LocaleCode {
				return nil, fmt.Errorf("named voice has an invalid language or locale pair")
			}
		} else {
			style := canonicalSupertonicVoiceID(id)
			if style == "" || (!IsHostedStyleLanguageCode(voice.LanguageCode) && !isNamedHostedLanguage(voice.LanguageCode)) || voice.LocaleCode != voice.LanguageCode {
				return nil, fmt.Errorf("style voice has an unsupported language pair")
			}
			family = "style"
		}
		if previous := familyByLanguage[voice.LanguageCode]; previous != "" && previous != family {
			return nil, fmt.Errorf("hosted voice catalog mixes renderer families for %s", voice.LanguageCode)
		}
		familyByLanguage[voice.LanguageCode] = family
		voice = withVoiceCapabilities(voice)
		voices = append(voices, voice)
	}
	if englishCount != 0 && englishCount != len(nanoVoices) {
		return nil, fmt.Errorf("hosted English catalog is incomplete")
	}
	defaults := make(map[string]Voice, len(envelope.LanguageDefaults))
	for language, candidate := range envelope.LanguageDefaults {
		language = strings.ToLower(strings.TrimSpace(language))
		id := CanonicalVoiceID(candidate.ID)
		if id == "" || !seen[id+":"+language] {
			return nil, fmt.Errorf("hosted voice catalog has an invalid language default")
		}
		candidate.ID = id
		candidate.LanguageCode = language
		defaults[language] = candidate
	}
	if len(defaults) == 0 {
		defaults = nil
	}
	mode := EnglishPaused
	if englishCount > 0 {
		mode = EnglishNano
	}
	if isEnvelope && envelope.Total == nil {
		return nil, fmt.Errorf("hosted voice catalog is missing its reported count")
	}
	return &HostedCatalog{English: mode, Voices: voices, LanguageDefaults: defaults}, nil
}

func isNamedHostedLanguage(language string) bool {
	for _, voice := range hostedNamedVoiceByID {
		if voice.LanguageCode == language {
			return true
		}
	}
	return false
}

func IsHostedStyleLanguageCode(language string) bool {
	for _, supported := range hostedStyleLanguageCodes {
		if language == supported {
			return true
		}
	}
	return false
}
