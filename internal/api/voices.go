package api

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// Voice represents a TTS voice.
type Voice struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Gender           string   `json:"gender"`
	Language         string   `json:"language"`
	LanguageCode     string   `json:"language_code,omitempty"`
	LocaleCode       string   `json:"locale_code,omitempty"`
	Engine           string   `json:"engine,omitempty"`
	Accent           string   `json:"accent,omitempty"`
	PreviewURL       string   `json:"preview_url,omitempty"`
	IsPremium        bool     `json:"is_premium,omitempty"`
	MinSpeed         *float64 `json:"min_speed,omitempty"`
	MaxSpeed         *float64 `json:"max_speed,omitempty"`
	RecommendedSpeed *float64 `json:"recommended_speed,omitempty"`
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

var hostedLanguageNames = map[string]string{
	"ar": "Arabic",
	"bg": "Bulgarian",
	"cs": "Czech",
	"da": "Danish",
	"de": "German",
	"el": "Greek",
	"es": "Spanish",
	"et": "Estonian",
	"fi": "Finnish",
	"fr": "French",
	"hi": "Hindi",
	"hr": "Croatian",
	"hu": "Hungarian",
	"id": "Indonesian",
	"it": "Italian",
	"ja": "Japanese",
	"ko": "Korean",
	"lt": "Lithuanian",
	"lv": "Latvian",
	"nl": "Dutch",
	"pl": "Polish",
	"pt": "Portuguese",
	"ro": "Romanian",
	"ru": "Russian",
	"sk": "Slovak",
	"sl": "Slovenian",
	"sv": "Swedish",
	"tr": "Turkish",
	"uk": "Ukrainian",
	"vi": "Vietnamese",
	"no": "Norwegian",
}

var hostedStyleLanguageCodes = []string{
	"bg", "cs", "da", "el", "et", "hr", "hu", "id", "lt", "lv", "ro", "ru", "sk", "sl", "tr", "uk", "vi",
}

var hostedStyleNativeNames = map[string]map[string][]string{
	"ar": {"Female": {"ليان", "مريم", "نور", "سارة", "ياسمين"}, "Male": {"عمر", "علي", "يوسف", "كريم", "سامي"}},
	"bg": {"Female": {"София", "Мария", "Елена", "Ива", "Анна"}, "Male": {"Георги", "Иван", "Никола", "Димитър", "Мартин"}},
	"cs": {"Female": {"Eliška", "Anna", "Tereza", "Adéla", "Sofie"}, "Male": {"Jakub", "Jan", "Tomáš", "Matěj", "Adam"}},
	"da": {"Female": {"Emma", "Freja", "Clara", "Ida", "Sofie"}, "Male": {"William", "Noah", "Oscar", "Emil", "Oliver"}},
	"de": {"Female": {"Emilia", "Hannah", "Mia", "Lina", "Clara"}, "Male": {"Noah", "Leon", "Finn", "Paul", "Elias"}},
	"el": {"Female": {"Μαρία", "Ελένη", "Σοφία", "Άννα", "Κατερίνα"}, "Male": {"Γιώργος", "Νίκος", "Γιάννης", "Δημήτρης", "Αλέξανδρος"}},
	"es": {"Female": {"Lucía", "Sofía", "Valentina", "Camila", "Isabella"}, "Male": {"Mateo", "Santiago", "Diego", "Alejandro", "Nicolás"}},
	"et": {"Female": {"Mia", "Sofia", "Emma", "Liisa", "Laura"}, "Male": {"Rasmus", "Karl", "Markus", "Robin", "Oliver"}},
	"fi": {"Female": {"Aino", "Eevi", "Sofia", "Helmi", "Aada"}, "Male": {"Eino", "Leo", "Onni", "Väinö", "Oliver"}},
	"fr": {"Female": {"Camille", "Léa", "Chloé", "Manon", "Inès"}, "Male": {"Louis", "Hugo", "Jules", "Lucas", "Gabriel"}},
	"hi": {"Female": {"अनन्या", "प्रिया", "काव्या", "नंदिनी", "ईशा"}, "Male": {"आरव", "अर्जुन", "विवान", "रोहन", "कबीर"}},
	"hr": {"Female": {"Mia", "Ema", "Lucija", "Petra", "Lana"}, "Male": {"Luka", "Ivan", "Marko", "Petar", "Matej"}},
	"hu": {"Female": {"Anna", "Luca", "Lili", "Emma", "Zsófia"}, "Male": {"Bence", "Máté", "Levente", "Ádám", "Dániel"}},
	"id": {"Female": {"Ayu", "Sari", "Dewi", "Putri", "Rina"}, "Male": {"Bima", "Rizky", "Andi", "Dimas", "Arif"}},
	"it": {"Female": {"Sofia", "Giulia", "Aurora", "Alice", "Ginevra"}, "Male": {"Leonardo", "Francesco", "Alessandro", "Lorenzo", "Matteo"}},
	"ja": {"Female": {"結衣", "咲良", "美咲", "陽葵", "葵"}, "Male": {"蓮", "陽翔", "湊", "大和", "悠真"}},
	"ko": {"Female": {"서연", "지민", "하은", "수아", "나윤"}, "Male": {"민준", "서준", "도윤", "지호", "하준"}},
	"lt": {"Female": {"Emilija", "Gabija", "Austėja", "Kamilė", "Ieva"}, "Male": {"Matas", "Lukas", "Dominykas", "Nojus", "Jokūbas"}},
	"lv": {"Female": {"Sofija", "Emīlija", "Alise", "Anna", "Marta"}, "Male": {"Roberts", "Olivers", "Markuss", "Emīls", "Rūdolfs"}},
	"nl": {"Female": {"Emma", "Sophie", "Julia", "Mila", "Tess"}, "Male": {"Daan", "Noah", "Lucas", "Sem", "Levi"}},
	"pl": {"Female": {"Zofia", "Zuzanna", "Hanna", "Maja", "Julia"}, "Male": {"Antoni", "Jan", "Aleksander", "Franciszek", "Jakub"}},
	"pt": {"Female": {"Sofia", "Alice", "Laura", "Valentina", "Helena"}, "Male": {"Miguel", "Davi", "Gabriel", "Rafael", "Lucas"}},
	"ro": {"Female": {"Maria", "Ioana", "Sofia", "Elena", "Ana"}, "Male": {"Andrei", "Alexandru", "Matei", "Luca", "David"}},
	"ru": {"Female": {"София", "Мария", "Анна", "Алиса", "Полина"}, "Male": {"Александр", "Михаил", "Артём", "Дмитрий", "Иван"}},
	"sk": {"Female": {"Sofia", "Ema", "Nina", "Viktória", "Natália"}, "Male": {"Jakub", "Adam", "Samuel", "Tomáš", "Matej"}},
	"sl": {"Female": {"Ema", "Zala", "Mia", "Lana", "Nika"}, "Male": {"Luka", "Nik", "Jakob", "Filip", "Žan"}},
	"sv": {"Female": {"Alice", "Maja", "Elsa", "Astrid", "Alma"}, "Male": {"William", "Liam", "Noah", "Elias", "Oscar"}},
	"tr": {"Female": {"Zeynep", "Elif", "Defne", "Asya", "Ece"}, "Male": {"Yusuf", "Emir", "Ömer", "Kerem", "Mert"}},
	"uk": {"Female": {"Софія", "Марія", "Анна", "Анастасія", "Олена"}, "Male": {"Артем", "Максим", "Олександр", "Дмитро", "Богдан"}},
	"vi": {"Female": {"Linh", "Mai", "An", "Hương", "Thảo"}, "Male": {"Minh", "Nam", "Dũng", "Huy", "Quân"}},
}

type englishVoiceSpec struct {
	wireSuffix string
	name       string
	locale     string
	gender     string
}

// The suffix is used only to validate old catalog rows against their verified
// speaker metadata. It is never returned as a public voice identity.
var englishVoiceSpecs = []englishVoiceSpec{
	{"af_alloy", "Alloy", "en-us", "female"},
	{"af_aoede", "Aoede", "en-us", "female"},
	{"af_bella", "Bella", "en-us", "female"},
	{"af_heart", "Heart", "en-us", "female"},
	{"af_jessica", "Jessica", "en-us", "female"},
	{"af_kore", "Kore", "en-us", "female"},
	{"af_nicole", "Nicole", "en-us", "female"},
	{"af_nova", "Nova", "en-us", "female"},
	{"af_river", "River", "en-us", "female"},
	{"af_sarah", "Sarah", "en-us", "female"},
	{"af_sky", "Sky", "en-us", "female"},
	{"am_adam", "Adam", "en-us", "male"},
	{"am_echo", "Echo", "en-us", "male"},
	{"am_eric", "Eric", "en-us", "male"},
	{"am_fenrir", "Fenrir", "en-us", "male"},
	{"am_liam", "Liam", "en-us", "male"},
	{"am_michael", "Michael", "en-us", "male"},
	{"am_onyx", "Onyx", "en-us", "male"},
	{"am_puck", "Puck", "en-us", "male"},
	{"am_santa", "Santa", "en-us", "male"},
	{"bf_alice", "Alice", "en-gb", "female"},
	{"bf_emma", "Emma", "en-gb", "female"},
	{"bf_isabella", "Isabella", "en-gb", "female"},
	{"bf_lily", "Lily", "en-gb", "female"},
	{"bm_daniel", "Daniel", "en-gb", "male"},
	{"bm_fable", "Fable", "en-gb", "male"},
	{"bm_george", "George", "en-gb", "male"},
	{"bm_lewis", "Lewis", "en-gb", "male"},
}

var englishVoicesByID, englishVoicesByWireSuffix = buildEnglishVoices()

func buildEnglishVoices() (map[string]Voice, map[string]englishVoiceSpec) {
	byID := make(map[string]Voice, len(englishVoiceSpecs))
	bySuffix := make(map[string]englishVoiceSpec, len(englishVoiceSpecs))
	for _, spec := range englishVoiceSpecs {
		publicName := strings.ToLower(spec.name)
		id := "voice:" + spec.locale + "-" + publicName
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
// for display and input normalization. Submission requires a live catalog.
func IsEnglishVoice(id string) bool {
	_, ok := englishVoiceID(id)
	return ok
}

// PublicVoiceID is a display projection only. Retired providers can still
// appear on recordings, even when no current catalog row maps their IDs.
func PublicVoiceID(id string) string {
	if publicID, ok := englishVoiceID(id); ok {
		return publicID
	}
	if namespace, value, ok := strings.Cut(id, ":"); ok &&
		(namespace != "voice" || strings.Contains(value, ":")) {
		return "unknown"
	}
	return id
}

func englishVoiceID(id string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(id))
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
// Voice codes verified against the live API at /api/v1/voices.
func CuratedVoices() []Voice {
	voices := make([]Voice, 0, len(englishVoicesByID)+len(hostedVoiceRows))
	for _, voice := range englishVoicesByID {
		voices = append(voices, voice)
	}
	SortVoices(voices)

	voices = append(voices, canonicalHostedVoices()...)

	for i := range voices {
		voices[i] = withVoiceCapabilities(voices[i])
	}

	return voices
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
	if _, ok := englishVoicesByID[id]; ok {
		return language == "en"
	}
	if named, ok := hostedNamedVoiceByID[id]; ok {
		return language == named.LanguageCode
	}
	style := canonicalHostedStyleVoiceID(id)
	if style == "" {
		return false
	}
	for _, code := range hostedStyleLanguageCodes {
		if language == code {
			return true
		}
	}
	return false
}

// CanonicalRetainedLanguageCode accepts an English voice's matching regional locale.
func CanonicalRetainedLanguageCode(voiceID, languageCode string) string {
	voiceID = CanonicalVoiceID(voiceID)
	languageCode = config.NormalizeLanguageCode(languageCode)
	if voice, ok := englishVoicesByID[voiceID]; ok {
		if languageCode == "en" || languageCode == voice.LocaleCode {
			return "en"
		}
		// Keep a mismatched regional tag intact so it cannot collapse to English.
		return languageCode
	}
	if named, ok := hostedNamedVoiceByID[voiceID]; ok {
		if languageCode == strings.ToLower(named.LocaleCode) || languageCode == strings.ToLower(named.LanguageCode) {
			return named.LanguageCode
		}
		// A different Spanish region, for example, must remain distinguishable.
		return languageCode
	}
	return languageCode
}

// CanonicalVoiceID normalizes supported current voice IDs and aliases. It
// returns an empty string for retired or unknown IDs.
func CanonicalVoiceID(voiceID string) string {
	normalized := strings.ToLower(strings.TrimSpace(voiceID))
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
		if languageCode != "" && normalizeFilterValue(voice.LanguageCode) != languageCode && normalizeFilterValue(voice.LocaleCode) != languageCode && normalizeFilterValue(voice.Accent) != languageCode {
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
	sort.SliceStable(voices, func(i, j int) bool {
		left, right := voices[i], voices[j]
		if left.Language != right.Language {
			return left.Language < right.Language
		}
		if left.ID != right.ID {
			if left.ID == "ru_m" || right.ID == "ru_m" {
				return left.ID == "ru_m"
			}
			return left.ID < right.ID
		}
		if left.LanguageCode != right.LanguageCode {
			return left.LanguageCode < right.LanguageCode
		}
		if left.Engine != right.Engine {
			return left.Engine < right.Engine
		}
		if left.Name != right.Name {
			return left.Name < right.Name
		}
		if left.Gender != right.Gender {
			return left.Gender < right.Gender
		}
		return left.IsPremium && !right.IsPremium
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
	if IsRussianVoice(voice.ID) {
		minSpeed = RussianSpeedMin
	}
	maxSpeed := AcceptedSpeedMax
	recommendedSpeed := RecommendedSpeed
	voice.MinSpeed = &minSpeed
	voice.MaxSpeed = &maxSpeed
	voice.RecommendedSpeed = &recommendedSpeed
	return voice
}

// parseVoiceResponse parses the upstream TTS API voice response.
// Tolerant to schema expansion — maps only the fields we need.
func parseVoiceResponse(raw json.RawMessage) ([]Voice, error) {
	var arr []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &arr); err == nil {
		if len(arr) == 0 {
			return []Voice{}, nil
		}
		english, err := validateEnglishCatalogRows(arr)
		if err != nil {
			return nil, err
		}
		var voices []Voice
		for _, item := range arr {
			var candidates []string
			for _, key := range []string{"voice_id", "code", "id"} {
				if value, ok := item[key]; ok {
					var candidate string
					if json.Unmarshal(value, &candidate) != nil {
						candidates = append(candidates, "")
						continue
					}
					candidates = append(candidates, candidate)
				}
			}
			if len(candidates) == 0 {
				continue
			}
			id := canonicalCatalogVoiceID(candidates[0], english.wireToPublic)
			consistent := id != ""
			for _, candidate := range candidates[1:] {
				if canonicalCatalogVoiceID(candidate, english.wireToPublic) != id {
					consistent = false
				}
			}
			if !consistent {
				continue
			}

			v := Voice{ID: id}
			_ = json.Unmarshal(item["name"], &v.Name)
			_ = json.Unmarshal(item["gender"], &v.Gender)
			_ = json.Unmarshal(item["language"], &v.Language)
			_ = json.Unmarshal(item["language_code"], &v.LanguageCode)
			_ = json.Unmarshal(item["locale_code"], &v.LocaleCode)
			_ = json.Unmarshal(item["engine"], &v.Engine)
			_ = json.Unmarshal(item["preview_url"], &v.PreviewURL)
			_ = json.Unmarshal(item["is_premium"], &v.IsPremium)
			v.LanguageCode = strings.ToLower(strings.TrimSpace(v.LanguageCode))

			codes := stringSliceRaw(item["supported_language_codes"])
			if len(codes) == 0 {
				codes = []string{v.LanguageCode}
			}
			voices = append(voices, expandVoiceModes(v, codes)...)
		}
		voices = RetainedVoices(voices)
		if len(voices) > 0 {
			return voices, nil
		}
		return nil, fmt.Errorf("voice response contained %d items but none had a valid retained voice-language pair", len(arr))
	}

	// Try object with voices array
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		if voicesRaw, ok := obj["voices"]; ok {
			return parseVoiceResponse(voicesRaw)
		}
	}

	return nil, fmt.Errorf("unexpected voice response format")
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
	if named, ok := hostedNamedVoiceByID[voice.ID]; ok {
		if voice.Engine != "" && !strings.EqualFold(strings.TrimSpace(voice.Engine), "hosted") {
			return nil
		}
		if voice.LanguageCode != named.LanguageCode || voice.LocaleCode != named.LocaleCode {
			return nil
		}
		voice.Engine = "hosted"
		return []Voice{withVoiceCapabilities(voice)}
	}
	id := canonicalHostedStyleVoiceID(voice.ID)
	if id == "" || (voice.Engine != "" && !strings.EqualFold(strings.TrimSpace(voice.Engine), "hosted")) {
		return nil
	}
	voice.ID = id
	seen := map[string]bool{}
	var expanded []Voice
	for _, rawCode := range supportedLanguageCodes {
		code := strings.ToLower(strings.TrimSpace(rawCode))
		if code == "" || seen[code] {
			continue
		}
		allowed := false
		for _, styleLanguage := range hostedStyleLanguageCodes {
			if code == styleLanguage {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}
		seen[code] = true
		mode := voice
		mode.Engine = "hosted"
		mode.LanguageCode = code
		mode.LocaleCode = code
		mode.Language = languageName(code)
		mode.Name = hostedStyleDisplayName(mode.ID, code, mode.Gender, mode.Name)
		expanded = append(expanded, withVoiceCapabilities(mode))
	}
	return expanded
}

func canonicalHostedStyleVoiceID(voiceID string) string {
	normalized := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(voiceID)), "+a")
	if len(normalized) == 5 && strings.HasPrefix(normalized, "st_") {
		voiceNumber := normalized[4]
		if (normalized[3] == 'f' || normalized[3] == 'm') && voiceNumber >= '1' && voiceNumber <= '5' {
			return normalized
		}
	}
	if len(normalized) == 2 {
		voiceNumber := normalized[1]
		if (normalized[0] == 'f' || normalized[0] == 'm') && voiceNumber >= '1' && voiceNumber <= '5' {
			return "st_" + normalized
		}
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
	if index < 0 || index > 4 {
		return fallback
	}

	namesByGender := hostedStyleNativeNames[languageCode]
	genderKey := ""
	switch {
	case strings.EqualFold(gender, "female"):
		genderKey = "Female"
	case strings.EqualFold(gender, "male"):
		genderKey = "Male"
	}
	names := namesByGender[genderKey]
	if len(names) <= index {
		return fallback
	}
	return names[index]
}

func stringSliceRaw(value json.RawMessage) []string {
	var codes []string
	_ = json.Unmarshal(value, &codes)
	return codes
}
