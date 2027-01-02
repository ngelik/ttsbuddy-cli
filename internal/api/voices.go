package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// Voice represents a TTS voice.
type Voice struct {
	SpeechControls   *SpeechControls `json:"speech_controls,omitempty"`
	IsDefault        bool            `json:"is_default,omitempty"`
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Gender           string          `json:"gender"`
	Language         string          `json:"language"`
	LanguageCode     string          `json:"language_code,omitempty"`
	LocaleCode       string          `json:"locale_code,omitempty"`
	Engine           string          `json:"engine,omitempty"`
	Accent           string          `json:"accent,omitempty"`
	PreviewURL       string          `json:"preview_url,omitempty"`
	IsPremium        bool            `json:"is_premium,omitempty"`
	MinSpeed         *float64        `json:"min_speed,omitempty"`
	MaxSpeed         *float64        `json:"max_speed,omitempty"`
	Speeds           []float64       `json:"speeds,omitempty"`
	RecommendedSpeed *float64        `json:"recommended_speed,omitempty"`
}

// Accepted speed metadata is shared by the agent API and provider adapter.
// Requests below 0.7 are accepted at the API boundary and then normalized by
// the hosted adapter to 0.8; they are not a separate lower request bound.
const (
	AcceptedSpeedMin = 0.5
	RussianSpeedMin  = 0.8
	AcceptedSpeedMax = 1.5
	RecommendedSpeed = 1.0
)

var hostedLanguageNames, hostedStyleNativeNames = func() (map[string]string, map[string]map[string][]string) {
	languages := map[string]string{}
	names := map[string]map[string][]string{}
	for _, row := range []struct{ code, language, female, male string }{
		{"ar", "Arabic", "ليان مريم نور سارة ياسمين", "عمر علي يوسف كريم سامي"},
		{"bg", "Bulgarian", "София Мария Елена Ива Анна", "Георги Иван Никола Димитър Мартин"},
		{"cs", "Czech", "Eliška Anna Tereza Adéla Sofie", "Jakub Jan Tomáš Matěj Adam"},
		{"da", "Danish", "Emma Freja Clara Ida Sofie", "William Noah Oscar Emil Oliver"},
		{"de", "German", "Emilia Hannah Mia Lina Clara", "Noah Leon Finn Paul Elias"},
		{"el", "Greek", "Μαρία Ελένη Σοφία Άννα Κατερίνα", "Γιώργος Νίκος Γιάννης Δημήτρης Αλέξανδρος"},
		{"es", "Spanish", "Lucía Sofía Valentina Camila Isabella", "Mateo Santiago Diego Alejandro Nicolás"},
		{"et", "Estonian", "Mia Sofia Emma Liisa Laura", "Rasmus Karl Markus Robin Oliver"},
		{"fi", "Finnish", "Aino Eevi Sofia Helmi Aada", "Eino Leo Onni Väinö Oliver"},
		{"fr", "French", "Camille Léa Chloé Manon Inès", "Louis Hugo Jules Lucas Gabriel"},
		{"hi", "Hindi", "अनन्या प्रिया काव्या नंदिनी ईशा", "आरव अर्जुन विवान रोहन कबीर"},
		{"hr", "Croatian", "Mia Ema Lucija Petra Lana", "Luka Ivan Marko Petar Matej"},
		{"hu", "Hungarian", "Anna Luca Lili Emma Zsófia", "Bence Máté Levente Ádám Dániel"},
		{"id", "Indonesian", "Ayu Sari Dewi Putri Rina", "Bima Rizky Andi Dimas Arif"},
		{"it", "Italian", "Sofia Giulia Aurora Alice Ginevra", "Leonardo Francesco Alessandro Lorenzo Matteo"},
		{"ja", "Japanese", "結衣 咲良 美咲 陽葵 葵", "蓮 陽翔 湊 大和 悠真"},
		{"ko", "Korean", "서연 지민 하은 수아 나윤", "민준 서준 도윤 지호 하준"},
		{"lt", "Lithuanian", "Emilija Gabija Austėja Kamilė Ieva", "Matas Lukas Dominykas Nojus Jokūbas"},
		{"lv", "Latvian", "Sofija Emīlija Alise Anna Marta", "Roberts Olivers Markuss Emīls Rūdolfs"},
		{"nl", "Dutch", "Emma Sophie Julia Mila Tess", "Daan Noah Lucas Sem Levi"},
		{"pl", "Polish", "Zofia Zuzanna Hanna Maja Julia", "Antoni Jan Aleksander Franciszek Jakub"},
		{"pt", "Portuguese", "Sofia Alice Laura Valentina Helena", "Miguel Davi Gabriel Rafael Lucas"},
		{"ro", "Romanian", "Maria Ioana Sofia Elena Ana", "Andrei Alexandru Matei Luca David"},
		{"ru", "Russian", "", ""},
		{"sk", "Slovak", "Sofia Ema Nina Viktória Natália", "Jakub Adam Samuel Tomáš Matej"},
		{"sl", "Slovenian", "Ema Zala Mia Lana Nika", "Luka Nik Jakob Filip Žan"},
		{"sv", "Swedish", "Alice Maja Elsa Astrid Alma", "William Liam Noah Elias Oscar"},
		{"tr", "Turkish", "Zeynep Elif Defne Asya Ece", "Yusuf Emir Ömer Kerem Mert"},
		{"uk", "Ukrainian", "Софія Марія Анна Анастасія Олена", "Артем Максим Олександр Дмитро Богдан"},
		{"vi", "Vietnamese", "Linh Mai An Hương Thảo", "Minh Nam Dũng Huy Quân"},
		{"no", "Norwegian", "", ""},
	} {
		languages[row.code] = row.language
		if row.female != "" {
			names[row.code] = map[string][]string{"Female": strings.Fields(row.female), "Male": strings.Fields(row.male)}
		}
	}
	return languages, names
}()

var hostedStyleLanguageCodes = []string{
	"bg", "cs", "da", "el", "et", "hr", "hu", "id", "lt", "lv", "ro", "sk", "sl", "tr", "uk", "vi",
}

type englishVoiceSpec struct {
	wireSuffix string
	name       string
	locale     string
	gender     string
}

// The Nano wire suffix and the English public ID describe the same speaker.
var englishVoiceSpecs = func() []englishVoiceSpec {
	var specs []englishVoiceSpec
	for _, group := range []struct{ prefix, locale, gender, names string }{
		{"af_", "en-us", "female", "Alloy Aoede Bella Heart Jessica Kore Nicole Nova River Sarah Sky"},
		{"am_", "en-us", "male", "Adam Echo Eric Fenrir Liam Michael Onyx Puck Santa"},
		{"bf_", "en-gb", "female", "Alice Emma Isabella Lily"},
		{"bm_", "en-gb", "male", "Daniel Fable George Lewis"},
	} {
		for _, name := range strings.Fields(group.names) {
			specs = append(specs, englishVoiceSpec{group.prefix + strings.ToLower(name), name, group.locale, group.gender})
		}
	}
	return specs
}()

var englishVoicesByID, englishVoicesByWireSuffix = buildEnglishVoices()

func buildEnglishVoices() (map[string]Voice, map[string]englishVoiceSpec) {
	byID := make(map[string]Voice, len(englishVoiceSpecs))
	bySuffix := make(map[string]englishVoiceSpec, len(englishVoiceSpecs))
	for _, spec := range englishVoiceSpecs {
		publicName := strings.ToLower(spec.name)
		id := englishPublicID(spec)
		language, accent := "American English", "en-US"
		if spec.locale == "en-gb" {
			language, accent = "British English", "en-GB"
		}
		gender := strings.ToUpper(spec.gender[:1]) + spec.gender[1:]
		voice := Voice{
			ID: id, Name: spec.name, Gender: gender, Language: language,
			LanguageCode: "en", LocaleCode: spec.locale, Engine: "hosted", Accent: accent,
		}
		voice.PreviewURL = "https://www.ttsbuddy.com/audio/voices/" + publicName + ".mp3"
		byID[id] = voice
		bySuffix[spec.wireSuffix] = spec
	}
	return byID, bySuffix
}

// IsEnglishVoice recognizes neutral English IDs and known historical suffixes
// for display and input normalization. This alone cannot authorize a selection.
func IsEnglishVoice(id string) bool {
	_, ok := englishVoiceID(id)
	return ok
}

// ExactNanoID accepts only an exact current CLI spelling or its canonical
// Nano wire spelling. Never infer a speaker from a historical provider suffix.
// The hosted route still has to admit this exact speaker before reservation.
func ExactNanoID(selected string) string {
	for _, spec := range englishVoiceSpecs {
		wire := "nano:" + spec.wireSuffix
		if selected == englishPublicID(spec) || selected == wire {
			return wire
		}
	}
	return ""
}

// PublicVoiceID is a display projection only. Retired providers can still
// appear on recordings, even when no current catalog row maps their IDs.
func PublicVoiceID(id string) string {
	if publicID, ok := englishVoiceID(id); ok {
		return publicID
	}
	// Project recordings from newly published Nano speakers without a
	// catalog fetch. Only a live catalog can authorize a new request.
	if publicID, _, _ := nanoIdentity(id); publicID != "" {
		return publicID
	}
	if namespace, value, ok := strings.Cut(id, ":"); ok &&
		(namespace != "voice" || strings.Contains(value, ":")) {
		return "unknown"
	}
	return id
}

func englishVoiceID(id string) (string, bool) {
	normalized := normalizeFilterValue(id)
	if _, ok := englishVoicesByID[normalized]; ok {
		return normalized, true
	}
	prefix, suffix, ok := strings.Cut(normalized, ":")
	if !ok || prefix == "" || strings.Contains(suffix, ":") {
		return "", false
	}
	if spec, ok := englishVoicesByWireSuffix[suffix]; ok {
		return englishPublicID(spec), true
	}
	return "", false
}

// CuratedVoices returns the offline-friendly curated voice list.
// Use /api/v1/voices to confirm current availability.
func CuratedVoices() []Voice {
	voices := curatedNonRussianVoices()
	for _, id := range []string{"ru_m", "ru_f"} {
		row := russianVoices[id]
		row.Engine, row.Language, row.IsPremium = "hosted", "Russian", true
		voices = append(voices, withVoiceCapabilities(row))
	}
	return voices
}

func curatedNonRussianVoices() []Voice {
	voices := make([]Voice, 0, len(englishVoicesByID)+len(hostedVoiceRows))
	for _, v := range englishVoicesByID {
		voices = append(voices, withVoiceCapabilities(v))
	}
	SortVoices(voices)
	return append(voices, canonicalHostedVoices()...)
}

// RetainedVoices returns only canonical voice-language pairs in the current
// hosted catalog. It also filters stale provider responses and unsupported
// language metadata before CLI discovery exposes the result.
func RetainedVoices(voices []Voice) []Voice {
	retained := make([]Voice, 0, len(voices))
	seen := make(map[string]bool, len(voices))
	for _, voice := range voices {
		modes := expandVoiceModes(voice, []string{voice.LanguageCode})
		if len(modes) != 1 {
			continue
		}
		voice = modes[0]
		pair := voice.ID + ":" + voice.LanguageCode
		if seen[pair] {
			continue
		}
		seen[pair] = true
		retained = append(retained, withVoiceCapabilities(voice))
	}
	return retained
}

// IsRetainedVoiceLanguagePair validates a new synthesis choice against the
// current canonical catalog. Historical requests should use their original
// accepted task identity instead of this new-selection check.
func IsRetainedVoiceLanguagePair(voiceID, languageCode string) bool {
	id := CanonicalVoiceID(voiceID)
	language := CanonicalRetainedLanguageCode(id, languageCode)
	if v, ok := namedVoice(id); ok {
		return language == v.LanguageCode
	}
	return canonicalHostedStyleVoiceID(id) != "" && IsHostedStyleLanguageCode(language)
}

func namedVoice(id string) (Voice, bool) {
	if v, ok := englishVoicesByID[id]; ok {
		return v, true
	}
	v, ok := hostedNamedVoiceByID[id]
	return v, ok
}

// A regional tag collapses to the language only for a matching voice.
func CanonicalRetainedLanguageCode(voiceID, languageCode string) string {
	language := config.NormalizeLanguageCode(languageCode)
	if v, ok := namedVoice(CanonicalVoiceID(voiceID)); ok && language == v.LocaleCode {
		return v.LanguageCode
	}
	return language
}

// CanonicalVoiceID normalizes supported current voice IDs and aliases. It
// returns an empty string for retired or unknown IDs.
func CanonicalVoiceID(voiceID string) string {
	normalized := normalizeFilterValue(voiceID)
	if publicID, ok := englishVoiceID(normalized); ok {
		return publicID
	}
	if _, ok := hostedVoiceByID(normalized); ok {
		return normalized
	}
	return canonicalHostedStyleVoiceID(normalized)
}

// IsRetainedLanguageCode validates a language against the current voice catalog.
func IsRetainedLanguageCode(languageCode string) bool {
	code := config.NormalizeLanguageCode(languageCode)
	_, ok := hostedLanguageNames[code]
	if ok || code == "en" {
		return true
	}
	for _, voice := range hostedNamedVoiceByID {
		if code == strings.ToLower(voice.LocaleCode) {
			return true
		}
	}
	return false
}

// FilterVoices returns voices matching the requested language and engine.
// Filters are normalized for surrounding whitespace and case, while matching
// the catalog's actual language_code and engine values. An empty filter is
// unconstrained; an unsupported value therefore produces an empty result.
func FilterVoices(voices []Voice, languageCode, engine string) []Voice {
	languageCode = config.NormalizeLanguageCode(languageCode)
	engine = normalizeFilterValue(engine)
	filtered := make([]Voice, 0, len(voices))
	for _, voice := range voices {
		if languageCode != "" && normalizeFilterValue(voice.LanguageCode) != languageCode && normalizeFilterValue(voice.LocaleCode) != languageCode {
			continue
		}
		if engine != "" && normalizeFilterValue(voice.Engine) != engine {
			continue
		}
		filtered = append(filtered, voice)
	}
	return filtered
}

// SortVoices applies the stable ordering used by the voices command.
func SortVoices(voices []Voice) {
	slices.SortStableFunc(voices, func(a, b Voice) int {
		if a.Language != b.Language {
			return cmp.Compare(a.Language, b.Language)
		}
		if a.IsDefault != b.IsDefault {
			if a.IsDefault {
				return -1
			}
			return 1
		}
		if (a.ID == "ru_m") != (b.ID == "ru_m") {
			if a.ID == "ru_m" {
				return -1
			}
			return 1
		}
		premium := 0
		if a.IsPremium != b.IsPremium {
			premium = 1
			if a.IsPremium {
				premium = -1
			}
		}
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.LanguageCode, b.LanguageCode),
			cmp.Compare(a.Engine, b.Engine), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Gender, b.Gender),
			premium)
	})
}

// RecommendedVoice selects one deterministic voice from a catalog. The
// synthesis default remains unchanged: this helper only chooses a result for
// an explicit voices --recommended request.
func RecommendedVoice(voices []Voice) (Voice, bool) {
	if len(voices) == 0 {
		return Voice{}, false
	}
	candidates := append([]Voice(nil), voices...)
	SortVoices(candidates)
	for _, voice := range candidates {
		if voice.IsDefault && voice.LanguageCode == "en" {
			return voice, true
		}
	}
	for _, voice := range candidates {
		if voice.IsDefault {
			return voice, true
		}
	}
	for _, preferredID := range []string{config.DefaultVoice, "voice:en-us-heart", "ru_m", "st_m1"} {
		for _, voice := range candidates {
			if voice.ID == preferredID {
				return voice, true
			}
		}
	}
	return candidates[0], true
}

func normalizeFilterValue(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func withVoiceCapabilities(voice Voice) Voice {
	minSpeed := AcceptedSpeedMin
	if voice.LanguageCode == "ru" || IsRussianVoice(voice.ID) {
		minSpeed = RussianSpeedMin
	}
	voice.MinSpeed = &minSpeed
	maxSpeed, recommended := AcceptedSpeedMax, RecommendedSpeed
	voice.MaxSpeed, voice.RecommendedSpeed = &maxSpeed, &recommended
	return voice
}

// parseVoiceResponse parses the upstream TTS API voice response.
// Tolerant to schema expansion — maps only the fields we need.
func parseVoiceResponse(raw json.RawMessage) ([]Voice, error) {
	var rows []catalogRow
	if json.Unmarshal(raw, &rows) != nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) == nil && obj["voices"] != nil {
			return parseVoiceResponse(obj["voices"])
		}
		return nil, fmt.Errorf("unexpected voice response format")
	}
	if len(rows) == 0 {
		return []Voice{}, nil
	}
	english, err := validateEnglishCatalogRows(rows)
	if err != nil {
		return nil, err
	}
	var voices []Voice
	for _, row := range rows {
		_, id := catalogIDs(row, english, false)
		if id == "" {
			continue
		}
		v := rowVoice(row)
		v.ID = id
		codes := stringSliceRaw(row["supported_language_codes"])
		if len(codes) == 0 {
			codes = []string{v.LanguageCode}
		}
		voices = append(voices, expandVoiceModes(v, codes)...)
	}
	if retained := RetainedVoices(voices); len(retained) > 0 {
		return retained, nil
	}
	return nil, fmt.Errorf("voice response contained %d items but none had a valid retained voice-language pair", len(rows))
}

func expandVoiceModes(voice Voice, supportedLanguageCodes []string) []Voice {
	if publicID, ok := englishVoiceID(voice.ID); ok {
		n := englishVoicesByID[publicID]
		for _, code := range supportedLanguageCodes {
			if strings.EqualFold(strings.TrimSpace(code), "en") {
				n.IsPremium = voice.IsPremium
				return []Voice{n}
			}
		}
		return nil
	}
	if voice.Engine != "" && !strings.EqualFold(strings.TrimSpace(voice.Engine), "hosted") {
		return nil
	}
	voice.Engine = "hosted"
	if named, ok := hostedNamedVoiceByID[voice.ID]; ok {
		if voice.LanguageCode != named.LanguageCode || voice.LocaleCode != named.LocaleCode {
			return nil
		}
		return []Voice{withVoiceCapabilities(voice)}
	}
	voice.ID = canonicalHostedStyleVoiceID(voice.ID)
	if voice.ID == "" {
		return nil
	}
	seen := map[string]bool{}
	var expanded []Voice
	for _, rawCode := range supportedLanguageCodes {
		code := normalizeFilterValue(rawCode)
		if seen[code] || !IsHostedStyleLanguageCode(code) {
			continue
		}
		seen[code] = true
		mode := voice
		mode.LanguageCode = code
		mode.LocaleCode = code
		mode.Language = languageName(code)
		mode.Name = hostedStyleDisplayName(mode.ID, code, mode.Gender, mode.Name)
		expanded = append(expanded, withVoiceCapabilities(mode))
	}
	return expanded
}

func canonicalHostedStyleVoiceID(voiceID string) string {
	suffix := strings.TrimPrefix(strings.TrimSuffix(normalizeFilterValue(voiceID), "+a"), "st_")
	if len(suffix) == 2 && (suffix[0] == 'f' || suffix[0] == 'm') && suffix[1] >= '1' && suffix[1] <= '5' {
		return "st_" + suffix
	}
	return ""
}

func languageName(code string) string {
	if name := hostedLanguageNames[code]; name != "" {
		return name
	}
	return strings.ToUpper(code)
}

func hostedStyleDisplayName(voiceID, languageCode, gender, fallback string) string {
	parts := strings.Split(strings.TrimPrefix(voiceID, "st_"), "")
	if len(parts) != 2 {
		return fallback
	}

	index := int(parts[1][0] - '1')
	if index <= 4 {
		for key, names := range hostedStyleNativeNames[languageCode] {
			if strings.EqualFold(gender, key) && index < len(names) {
				return names[index]
			}
		}
	}
	return fallback
}

func stringSliceRaw(value json.RawMessage) []string {
	var codes []string
	_ = json.Unmarshal(value, &codes)
	return codes
}
