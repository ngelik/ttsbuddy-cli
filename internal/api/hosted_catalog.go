package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type EnglishMode string

const (
	EnglishNamed  EnglishMode = "named"
	EnglishLegacy EnglishMode = "legacy"
	EnglishPaused EnglishMode = "paused"
)

type HostedCatalog struct {
	LocaleDefaults   map[string]Voice
	Revision         string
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
	if catalog.Revision != "" {
		return catalog.submissionIDs[trimmed]
	}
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
	for _, row := range rows {
		wireID := strings.TrimSpace(catalogRowID(row))
		id := strings.ToLower(wireID)
		v := rowVoice(row)
		en := v.LanguageCode == "en"
		if en && canonicalHostedStyleVoiceID(id) != "" {
			continue
		}
		locale, engine := normalizeFilterValue(v.LocaleCode), strings.TrimSpace(v.Engine)
		gender := strings.TrimSpace(v.Gender)
		if expected, neutral := englishVoicesByID[id]; neutral {
			if !en || v.Name != expected.Name || !strings.EqualFold(gender, expected.Gender) ||
				locale != expected.LocaleCode || !strings.EqualFold(engine, "hosted") {
				return validation, fmt.Errorf("catalog contains mismatched english public metadata")
			}
			validation.count++
			if _, seen := validation.publicToWire[id]; seen {
				return validation, fmt.Errorf("catalog contains a duplicate english identity")
			}
			validation.neutralCount++
		} else {
			current, suffix, ok := strings.Cut(id, ":")
			spec, known := englishVoicesByWireSuffix[suffix]
			if !en && !known {
				continue
			}
			if !ok || strings.Contains(suffix, ":") || known && current == "" {
				return validation, fmt.Errorf("catalog contains a malformed english identity")
			}
			if !known {
				return validation, fmt.Errorf("catalog contains an unrelated english identity")
			}
			if !en || v.Name != spec.name || !strings.EqualFold(gender, spec.gender) || locale != spec.locale || engine == "" {
				return validation, fmt.Errorf("catalog contains mismatched english wire metadata")
			}
			if prefix != "" && prefix != current {
				return validation, fmt.Errorf("catalog mixes english wire identity prefixes")
			}
			engine = strings.ToLower(engine)
			if wireEngine != "" && wireEngine != engine {
				return validation, fmt.Errorf("catalog mixes english wire engines")
			}
			if current != engine {
				return validation, fmt.Errorf("catalog english wire prefix does not match its engine")
			}
			prefix, wireEngine = current, engine
			id = englishPublicID(spec)
			if _, seen := validation.publicToWire[id]; seen {
				return validation, fmt.Errorf("catalog contains a duplicate english identity")
			}
			validation.wireToPublic[wireID] = id
			validation.wireCount++
			validation.count++
		}
		validation.publicToWire[id] = wireID
	}
	if validation.neutralCount > 0 && validation.wireCount > 0 {
		return validation, fmt.Errorf("catalog mixes public and legacy english identities")
	}
	if validation.count != 0 && validation.count != len(englishVoiceSpecs) {
		return validation, fmt.Errorf("english voice catalog is incomplete")
	}
	return validation, nil
}

type catalogRow = map[string]json.RawMessage

// Decode fields independently. Unknown or ill-typed optional fields use zero values.
func rowValue[T any](row catalogRow, key string) (value T) {
	_ = json.Unmarshal(row[key], &value)
	return value
}

func rowVoice(row catalogRow) Voice {
	return Voice{
		Name: rowValue[string](row, "name"), Gender: rowValue[string](row, "gender"),
		Language: rowValue[string](row, "language"), LanguageCode: normalizeFilterValue(rowValue[string](row, "language_code")),
		LocaleCode: rowValue[string](row, "locale_code"), Engine: rowValue[string](row, "engine"),
		PreviewURL: rowValue[string](row, "preview_url"), IsPremium: rowValue[bool](row, "is_premium"),
	}
}

func catalogRowID(row catalogRow) string {
	for _, key := range []string{"code", "voice_id", "id"} {
		if id := rowValue[string](row, key); strings.TrimSpace(id) != "" {
			return id
		}
	}
	return ""
}

// Live discovery ignores empty aliases. The legacy parser rejects any present invalid alias.
func catalogIDs(row catalogRow, english englishCatalogValidation, allowEmpty bool) (wire, public string) {
	for _, key := range []string{"code", "voice_id", "id"} {
		if _, ok := row[key]; !ok {
			continue
		}
		id := rowValue[string](row, key)
		if id == "" && allowEmpty {
			continue
		}
		canonical := canonicalCatalogVoiceID(id, english.wireToPublic)
		if canonical == "" || public != "" && public != canonical {
			return "", ""
		}
		if public == "" {
			wire, public = id, canonical
		}
	}
	return wire, public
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

// Keep the bundled order, including late additions and historical URL spellings.
var hostedVoiceRows = func() []Voice {
	aliases := map[string]string{
		"Lucía-Sol": "lucia-sol",
		"Noémie":    "noemie",
		"Maëlys":    "maelys",
		"Solène":    "solene",
		"Débora":    "debora",
		"Flávia":    "flavia",
		"Kauã":      "kaua",
		"Otávio":    "otavio",
		"Hélène":    "helene",
		"Paweł":     "pawe",
		"Łukasz":    "ukasz",
		"Michał":    "micha",
	}
	accents := map[string]string{"es-es": "Spain", "es-mx": "Mexico"}
	var voices []Voice
	for _, group := range []struct{ locale, gender, names string }{
		{"es-es", "female", "Noa Lucía-Sol Candela Celia Alba Alicia"},
		{"es-es", "male", "Marcos Borja Iker Nuno Izan Guillermo"},
		{"es-mx", "female", "Rebeca Regina Danae Azucena Jimena Ximena"},
		{"es-mx", "male", "Lalo Aldo Yael Ulises Leonel Nico"},
		{"de-de", "female", "Nele Jette Annika Jule Lotta Josefine"},
		{"de-de", "male", "Anton Mirko Mats Henrik Leon Mika"},
		{"fr-fr", "female", "Noémie Coralie Tiphaine Maëlys Orianne Solène"},
		{"fr-fr", "male", "Augustin Arnaud Jules Baptiste Lucien Marius"},
		{"pt-br", "female", "Manuela-Lu Isadora Débora Rafaela Clarice Flávia"},
		{"pt-br", "male", "Davi Igor Kauã Vitor Otávio Marcelo"},
		{"fr-fr", "female", "Ninon"},
		{"es-es", "female", "Nerea"},
		{"de-de", "female", "Svea"},
		{"fr-fr", "female", "Lilou Hélène"},
		{"it-it", "female", "Giulia Martina Francesca"},
		{"it-it", "male", "Luca Matteo Corrado"},
		{"ar", "female", "Asma Zainab Tala"},
		{"ar", "male", "Ammar Bilal Suhaib"},
		{"hi-in", "female", "Neha Priya Shreya"},
		{"hi-in", "male", "Siddharth Aditya Rahul"},
		{"sv-se", "male", "Mattias Gustav Fredrik"},
		{"ko-kr", "female", "Yerin Mijin Hyesun"},
		{"ko-kr", "male", "Hyunwoo Jinwoo Kyungmin"},
		{"pl-pl", "female", "Karolina Marta Natalia"},
		{"pl-pl", "male", "Paweł Łukasz Michał"},
		{"nl-nl", "female", "Ingrid Eva Annemiek"},
		{"nl-nl", "male", "Thijs Rutger Maarten"},
		{"sv-se", "female", "Lovisa Maja Saga"},
		{"fi-fi", "female", "Emmi Aino"},
		{"fi-fi", "male", "Sami Petri Juha"},
		{"no-no", "female", "Hanne Marte"},
		{"no-no", "male", "Eirik Morten Kjetil"},
		{"ja-jp", "female", "Yui Rina Haruka"},
		{"ja-jp", "male", "Kenji Takumi Haruto"},
	} {
		code, _, _ := strings.Cut(group.locale, "-")
		for _, name := range strings.Fields(group.names) {
			slug := aliases[name]
			if slug == "" {
				slug = strings.ToLower(name)
			}
			sample := group.locale + "-" + slug
			voices = append(voices, Voice{
				ID: "voice:" + sample, Name: name, Gender: group.gender, Language: languageName(code),
				LanguageCode: code, LocaleCode: group.locale, Engine: "hosted", Accent: accents[group.locale],
				PreviewURL: "/audio/samples/" + sample + ".mp3",
			})
		}
	}
	for _, code := range hostedStyleLanguageCodes {
		for _, gender := range []string{"Male", "Female"} {
			for i, name := range hostedStyleNativeNames[code][gender] {
				voices = append(voices, Voice{
					ID:   fmt.Sprintf("st_%s%d", strings.ToLower(gender[:1]), i+1),
					Name: name, Gender: strings.ToLower(gender), Language: languageName(code),
					LanguageCode: code, LocaleCode: code, Engine: "hosted", IsPremium: true,
				})
			}
		}
	}
	return voices
}()

// Offline discovery is informational. Submission always checks the live pair.
var russianVoices = map[string]Voice{
	"ru_m": {ID: "ru_m", Name: "Алексей", Gender: "male", LanguageCode: "ru", LocaleCode: "ru", PreviewURL: "/audio/samples/ru-m.mp3"},
	"ru_f": {ID: "ru_f", Name: "Ирина", Gender: "female", LanguageCode: "ru", LocaleCode: "ru", PreviewURL: "/audio/samples/ru-f.mp3"},
}

func IsRussianVoice(id string) bool {
	_, ok := russianVoices[id]
	return ok
}

var hostedVoiceByIDMap, hostedNamedVoiceByID = func() (map[string]Voice, map[string]Voice) {
	all, named := map[string]Voice{}, map[string]Voice{}
	for id, v := range russianVoices {
		all[id], named[id] = v, v
	}
	for _, v := range hostedVoiceRows {
		all[v.ID] = v
		if strings.HasPrefix(v.ID, "voice:") {
			named[v.ID] = v
		}
	}
	return all, named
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

// ParseHostedCatalog also accepts older catalogs from custom endpoints.
func ParseHostedCatalog(raw json.RawMessage) (*HostedCatalog, error) {
	return parseHostedCatalog(raw, false)
}

func parseHostedCatalog(raw json.RawMessage, publicV1 bool) (*HostedCatalog, error) {
	var envelope struct {
		Codes            []string                   `json:"supported_language_codes"`
		Labels           []string                   `json:"languages"`
		Grades           []string                   `json:"quality_grades"`
		LocaleDefaults   map[string]string          `json:"locale_defaults"`
		Schema           json.RawMessage            `json:"schema_version"`
		Revision         json.RawMessage            `json:"catalog_revision"`
		Voices           json.RawMessage            `json:"voices"`
		Total            *int                       `json:"total_count"`
		LanguageDefaults map[string]json.RawMessage `json:"language_defaults"`
	}
	rows := raw
	isEnvelope := json.Unmarshal(raw, &envelope) == nil && len(envelope.Voices) > 0
	if isEnvelope {
		rows = envelope.Voices
	}
	var wireRows []catalogRow
	if json.Unmarshal(rows, &wireRows) != nil || len(wireRows) == 0 || len(wireRows) > 4096 ||
		envelope.Total != nil && *envelope.Total != len(wireRows) {
		return nil, fmt.Errorf("hosted voice catalog is incomplete or inconsistent")
	}
	if publicV1 {
		// A partial or rolled-back public response must not silently select a
		// bundled default. Custom and candidate endpoints can still use legacy formats.
		if !isEnvelope || envelope.Schema == nil || envelope.LocaleDefaults == nil ||
			len(envelope.Labels) == 0 || envelope.Grades == nil ||
			len(envelope.Codes) != len(envelope.LanguageDefaults) || !slices.IsSorted(envelope.Codes) {
			return nil, errRuntimeCatalog
		}
		for i, code := range envelope.Codes {
			if _, ok := envelope.LanguageDefaults[code]; !ok || (i > 0 && envelope.Codes[i-1] == code) {
				return nil, errRuntimeCatalog
			}
		}
	}
	if envelope.Schema != nil || envelope.Revision != nil {
		var revision string
		if string(envelope.Schema) != "1" || envelope.Total == nil || json.Unmarshal(envelope.Revision, &revision) != nil {
			return nil, errRuntimeCatalog
		}
		return parseRuntimeCatalog(wireRows, revision, envelope.LanguageDefaults, envelope.LocaleDefaults)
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
		wireID, id := catalogIDs(row, english, true)
		if id == "" {
			return nil, fmt.Errorf("hosted voice catalog has a duplicate or inconsistent identity")
		}
		voice := rowVoice(row)
		voice.ID = id
		voice.LocaleCode = normalizeFilterValue(voice.LocaleCode)
		voice.Accent = rowValue[string](row, "accent")
		if voice.LanguageCode == "" || voice.Name == "" || voice.Gender == "" {
			return nil, fmt.Errorf("hosted voice catalog contains an incomplete voice")
		}
		supported := stringSliceRaw(row["supported_language_codes"])
		if len(supported) > 0 && (len(supported) != 1 || normalizeFilterValue(supported[0]) != voice.LanguageCode) {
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
			family = "russian"
		} else if expected, named := hostedNamedVoiceByID[id]; named {
			if voice.LanguageCode != expected.LanguageCode || voice.LocaleCode != expected.LocaleCode {
				return nil, fmt.Errorf("named voice has an invalid language or locale pair")
			}
		} else {
			style := canonicalHostedStyleVoiceID(id)
			if voice.LanguageCode == "ru" && style != "" && voice.LocaleCode == "ru" {
				// An older host or proxy can still serve the pre-cutover inventory.
				continue
			}
			if style == "" || (!IsHostedStyleLanguageCode(voice.LanguageCode) && !isNamedHostedLanguage(voice.LanguageCode)) || voice.LocaleCode != voice.LanguageCode {
				return nil, fmt.Errorf("style voice has an unsupported language pair")
			}
			family = "style"
		}
		if previous := familyByLanguage[voice.LanguageCode]; previous != "" && previous != family {
			return nil, fmt.Errorf("hosted voice catalog mixes renderer families for %s", voice.LanguageCode)
		}
		familyByLanguage[voice.LanguageCode] = family
		voices = append(voices, withVoiceCapabilities(voice))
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
		language = normalizeFilterValue(language)
		id := canonicalCatalogVoiceID(candidate.ID, english.wireToPublic)
		if language == "ru" && canonicalHostedStyleVoiceID(id) != "" {
			continue
		}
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
	return slices.Contains(hostedStyleLanguageCodes, language)
}
