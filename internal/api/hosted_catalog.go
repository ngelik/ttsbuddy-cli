package api

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

type EnglishMode string

const (
	EnglishNamed  EnglishMode = "named"
	EnglishLegacy EnglishMode = "legacy"
	EnglishPaused EnglishMode = "paused"
)

type HostedCatalog struct {
	English          EnglishMode
	Voices           []Voice
	LanguageDefaults map[string]Voice
	submissionIDs    map[string]string
}

// SubmissionVoiceID resolves a neutral English ID or exact current catalog
// wire ID to the live catalog's original submission ID. Other voice IDs pass
// through unchanged.
func (catalog *HostedCatalog) SubmissionVoiceID(id string) string {
	if catalog == nil {
		return ""
	}
	trimmed := strings.TrimSpace(id)
	normalized := strings.ToLower(trimmed)
	if _, neutral := englishVoicesByID[normalized]; neutral {
		return catalog.submissionIDs[normalized]
	}
	if wireID, current := catalog.submissionIDs[trimmed]; current {
		return wireID
	}
	if looksLikeEnglishVoiceID(normalized) {
		return ""
	}
	return id
}

func looksLikeEnglishVoiceID(id string) bool {
	if strings.HasPrefix(id, "voice:en-us-") || strings.HasPrefix(id, "voice:en-gb-") {
		return true
	}
	colon := strings.LastIndexByte(id, ':')
	if colon < 0 {
		return false
	}
	suffix := id[colon+1:]
	_, ok := englishVoicesByWireSuffix[suffix]
	return ok
}

type englishCatalogValidation struct {
	wireToPublic map[string]string
	publicToWire map[string]string
	count        int
	neutralCount int
	wireCount    int
}

func validateEnglishCatalogRows(rows []map[string]json.RawMessage) (englishCatalogValidation, error) {
	validation := englishCatalogValidation{
		wireToPublic: make(map[string]string),
		publicToWire: make(map[string]string),
	}
	prefix, wireEngine := "", ""
	seen := make(map[string]bool)
	for _, row := range rows {
		id := catalogRowID(row)
		var name, gender, languageCode, localeCode, engine string
		_ = json.Unmarshal(row["name"], &name)
		_ = json.Unmarshal(row["gender"], &gender)
		_ = json.Unmarshal(row["language_code"], &languageCode)
		_ = json.Unmarshal(row["locale_code"], &localeCode)
		_ = json.Unmarshal(row["engine"], &engine)
		languageCode = strings.ToLower(strings.TrimSpace(languageCode))
		localeCode = strings.ToLower(strings.TrimSpace(localeCode))
		wireID := strings.TrimSpace(id)
		id = strings.ToLower(wireID)
		if languageCode == "en" && canonicalHostedStyleVoiceID(id) != "" {
			continue
		}

		if expected, neutral := englishVoicesByID[id]; neutral {
			if languageCode != "en" || name != expected.Name ||
				!strings.EqualFold(strings.TrimSpace(gender), expected.Gender) ||
				localeCode != expected.LocaleCode || !strings.EqualFold(strings.TrimSpace(engine), "hosted") {
				return validation, fmt.Errorf("catalog contains mismatched english public metadata")
			}
			validation.count++
			if seen[id] {
				return validation, fmt.Errorf("catalog contains a duplicate english identity")
			}
			seen[id] = true
			validation.neutralCount++
			validation.publicToWire[id] = wireID
			continue
		}

		_, suffix, hasColon := strings.Cut(id, ":")
		possibleWire := hasColon && !strings.Contains(suffix, ":")
		_, knownSuffix := englishVoicesByWireSuffix[suffix]
		if languageCode != "en" && !knownSuffix {
			continue
		}
		if !possibleWire {
			return validation, fmt.Errorf("catalog contains a malformed english identity")
		}
		expected, knownSuffix := englishVoicesByWireSuffix[suffix]
		if !knownSuffix {
			return validation, fmt.Errorf("catalog contains an unrelated english identity")
		}
		currentPrefix := strings.TrimSuffix(id, ":"+suffix)
		if currentPrefix == "" || strings.Contains(currentPrefix, ":") {
			return validation, fmt.Errorf("catalog contains a malformed english identity")
		}
		if name != expected.name || !strings.EqualFold(strings.TrimSpace(gender), expected.gender) ||
			languageCode != "en" || localeCode != expected.locale || strings.TrimSpace(engine) == "" {
			return validation, fmt.Errorf("catalog contains mismatched english wire metadata")
		}
		if prefix != "" && prefix != currentPrefix {
			return validation, fmt.Errorf("catalog mixes english wire identity prefixes")
		}
		if wireEngine != "" && wireEngine != strings.ToLower(strings.TrimSpace(engine)) {
			return validation, fmt.Errorf("catalog mixes english wire engines")
		}
		prefix = currentPrefix
		wireEngine = strings.ToLower(strings.TrimSpace(engine))
		if currentPrefix != wireEngine {
			return validation, fmt.Errorf("catalog english wire prefix does not match its engine")
		}
		publicID := englishPublicID(expected)
		if seen[publicID] {
			return validation, fmt.Errorf("catalog contains a duplicate english identity")
		}
		seen[publicID] = true
		validation.count++
		validation.wireCount++
		validation.wireToPublic[wireID] = publicID
		validation.publicToWire[publicID] = wireID
	}
	if validation.neutralCount > 0 && validation.wireCount > 0 {
		return validation, fmt.Errorf("catalog mixes public and legacy english identities")
	}
	if validation.count != 0 && validation.count != len(englishVoiceSpecs) {
		return validation, fmt.Errorf("english voice catalog is incomplete")
	}
	return validation, nil
}

func catalogRowID(row map[string]json.RawMessage) string {
	for _, key := range []string{"code", "voice_id", "id"} {
		var id string
		if json.Unmarshal(row[key], &id) == nil && strings.TrimSpace(id) != "" {
			return id
		}
	}
	return ""
}

func englishPublicID(spec englishVoiceSpec) string {
	return "voice:" + spec.locale + "-" + strings.ToLower(spec.name)
}

func canonicalCatalogVoiceID(id string, currentWireIDs map[string]string) string {
	trimmed := strings.TrimSpace(id)
	if publicID, ok := currentWireIDs[trimmed]; ok {
		return publicID
	}
	normalized := strings.ToLower(trimmed)
	if _, ok := englishVoicesByID[normalized]; ok {
		return normalized
	}
	if looksLikeEnglishVoiceID(normalized) {
		return ""
	}
	return CanonicalVoiceID(normalized)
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

// These IDs are known to the client but advertised only by a ready live
// catalog. Keep the offline inventory compatible with the legacy service.
var russianVoices = map[string]Voice{
	"ru_m": {ID: "ru_m", Name: "Алексей", Gender: "male", LanguageCode: "ru", LocaleCode: "ru", PreviewURL: "/audio/samples/ru-m.mp3"},
	"ru_f": {ID: "ru_f", Name: "Ирина", Gender: "female", LanguageCode: "ru", LocaleCode: "ru", PreviewURL: "/audio/samples/ru-f.mp3"},
}

func IsRussianVoice(id string) bool {
	_, ok := russianVoices[id]
	return ok
}

var hostedVoiceByIDMap = func() map[string]Voice {
	rows := make(map[string]Voice, len(hostedVoiceRows))
	for id, voice := range russianVoices {
		rows[id] = voice
	}
	for _, voice := range hostedVoiceRows {
		rows[voice.ID] = voice
	}
	return rows
}()

var hostedNamedVoiceByID = func() map[string]Voice {
	rows := make(map[string]Voice, 123)
	for _, voice := range hostedVoiceByIDMap {
		if IsRussianVoice(voice.ID) || len(voice.ID) >= 6 && voice.ID[:6] == "voice:" {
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

// ParseHostedCatalog accepts only the complete neutral catalog. Older clients
// are served a negotiated legacy response at the API boundary.
func ParseHostedCatalog(raw json.RawMessage) (*HostedCatalog, error) {
	var envelope struct {
		Voices           json.RawMessage            `json:"voices"`
		Total            *int                       `json:"total_count"`
		LanguageDefaults map[string]json.RawMessage `json:"language_defaults"`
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
	english, err := validateEnglishCatalogRows(wireRows)
	if err != nil {
		return nil, err
	}
	voices := make([]Voice, 0, len(wireRows))
	seen := make(map[string]bool, len(wireRows))
	familyByLanguage := make(map[string]string)
	englishCount := 0
	submissionIDs := make(map[string]string, len(english.publicToWire)*2)
	for _, row := range wireRows {
		var code, legacyID, voiceID string
		_ = json.Unmarshal(row["code"], &code)
		_ = json.Unmarshal(row["id"], &legacyID)
		_ = json.Unmarshal(row["voice_id"], &voiceID)
		wireID := code
		if wireID == "" {
			wireID = voiceID
		}
		if wireID == "" {
			wireID = legacyID
		}
		id := canonicalCatalogVoiceID(wireID, english.wireToPublic)
		if id == "" ||
			(code != "" && canonicalCatalogVoiceID(code, english.wireToPublic) != id) ||
			(legacyID != "" && canonicalCatalogVoiceID(legacyID, english.wireToPublic) != id) ||
			(voiceID != "" && canonicalCatalogVoiceID(voiceID, english.wireToPublic) != id) {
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
		if expected, isEnglish := englishVoicesByID[id]; isEnglish {
			currentWireID, validated := english.publicToWire[id]
			if !validated || (english.neutralCount > 0 && voice.Engine != "hosted") {
				return nil, fmt.Errorf("hosted English catalog has no validated submission identity")
			}
			voice.Engine = "hosted"
			voice.PreviewURL = expected.PreviewURL
			voice.Accent = expected.Accent
			family = "english"
			englishCount++
			submissionIDs[id] = currentWireID
			submissionIDs[currentWireID] = currentWireID
		} else if voice.Engine != "hosted" {
			return nil, fmt.Errorf("hosted voice catalog contains unsupported metadata")
		} else if expected, russian := russianVoices[id]; russian {
			var sampleRate int
			if wireID != id || voice.LanguageCode != "ru" || voice.LocaleCode != "ru" ||
				voice.Name != expected.Name || voice.Gender != expected.Gender ||
				voice.PreviewURL != expected.PreviewURL || !voice.IsPremium ||
				len(supported) != 1 || supported[0] != "ru" ||
				json.Unmarshal(row["sample_rate"], &sampleRate) != nil || sampleRate != 24000 {
				return nil, fmt.Errorf("hosted Russian voice has invalid metadata")
			}
			// The two Russian speakers coexist with the existing style choices.
			family = "style"
		} else if expected, named := hostedNamedVoiceByID[id]; named {
			if voice.LanguageCode != expected.LanguageCode || voice.LocaleCode != expected.LocaleCode {
				return nil, fmt.Errorf("named voice has an invalid language or locale pair")
			}
		} else {
			style := canonicalHostedStyleVoiceID(id)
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
	if englishCount != 0 && englishCount != len(englishVoiceSpecs) {
		return nil, fmt.Errorf("hosted English catalog is incomplete")
	}
	defaults := make(map[string]Voice, len(envelope.LanguageDefaults))
	for language, rawDefault := range envelope.LanguageDefaults {
		var candidate Voice
		if json.Unmarshal(rawDefault, &candidate.ID) != nil && json.Unmarshal(rawDefault, &candidate) != nil {
			return nil, fmt.Errorf("hosted voice catalog has an invalid language default")
		}
		language = strings.ToLower(strings.TrimSpace(language))
		id := canonicalCatalogVoiceID(candidate.ID, english.wireToPublic)
		if id == "" || !seen[id+":"+language] {
			return nil, fmt.Errorf("hosted voice catalog has an invalid language default")
		}
		candidate.ID = id
		candidate.LanguageCode = language
		defaults[language] = candidate
	}
	if seen["ru_m:ru"] || seen["ru_f:ru"] {
		if !seen["ru_m:ru"] || !seen["ru_f:ru"] || defaults["ru"].ID != "ru_m" {
			return nil, fmt.Errorf("hosted Russian voice catalog is incomplete")
		}
	}
	if len(defaults) == 0 {
		defaults = nil
	}
	mode := EnglishPaused
	if englishCount > 0 {
		mode = EnglishNamed
	}
	if isEnvelope && envelope.Total == nil {
		return nil, fmt.Errorf("hosted voice catalog is missing its reported count")
	}
	return &HostedCatalog{English: mode, Voices: voices, LanguageDefaults: defaults, submissionIDs: submissionIDs}, nil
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
