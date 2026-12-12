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

const supertonicEngine = "hosted"

// Accepted speed metadata is shared by the agent API and provider adapter.
// Supertonic requests below 0.7 are accepted at the API boundary and then
// normalized by the provider adapter to 0.8; they are not a separate lower
// request bound.
const (
	AcceptedSpeedMin = 0.5
	AcceptedSpeedMax = 1.5
	RecommendedSpeed = 1.0
)

var supertonicLanguageNames = map[string]string{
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

var supertonicNativeNames = map[string]map[string][]string{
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

// Keep the offline catalog pinned to the same revision as the hosted voice previews.
const nanoPreviewBase = "https://www.ttsbuddy.com/audio/nano-edge/74ec0d16e3271ff5db552502651ce0b98c6fe6a1/"

var nanoVoices = func() map[string]Voice {
	speakers := strings.Fields(`af_alloy af_aoede af_bella af_heart af_jessica af_kore af_nicole af_nova af_river af_sarah af_sky
am_adam am_echo am_eric am_fenrir am_liam am_michael am_onyx am_puck am_santa
bf_alice bf_emma bf_isabella bf_lily bm_daniel bm_fable bm_george bm_lewis`)
	voices := make(map[string]Voice, len(speakers))
	for _, speaker := range speakers {
		language, accent, gender := "American English", "en-US", "Female"
		if speaker[0] == 'b' {
			language, accent = "British English", "en-GB"
		}
		if speaker[1] == 'm' {
			gender = "Male"
		}
		name := speaker[3:]
		id := "nano:" + speaker
		voices[id] = Voice{
			ID: id, Name: strings.ToUpper(name[:1]) + name[1:], Gender: gender,
			Language: language, LanguageCode: "en", LocaleCode: strings.ToLower(accent), Engine: "nano", Accent: accent,
			PreviewURL: nanoPreviewBase + speaker + ".mp3",
		}
	}
	return voices
}()

// CuratedVoices returns the offline-friendly curated voice list.
// Voice codes verified against the live API at /api/v1/voices.
func CuratedVoices() []Voice {
	var voices []Voice
	for _, voice := range nanoVoices {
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
	if _, ok := nanoVoices[id]; ok {
		return language == "en"
	}
	if named, ok := hostedNamedVoiceByID[id]; ok {
		return language == named.LanguageCode
	}
	style := canonicalSupertonicVoiceID(id)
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

// CanonicalRetainedLanguageCode accepts a Nano speaker's matching regional locale.
func CanonicalRetainedLanguageCode(voiceID, languageCode string) string {
	voiceID = CanonicalVoiceID(voiceID)
	languageCode = strings.ToLower(strings.TrimSpace(languageCode))
	if voice, ok := nanoVoices[voiceID]; ok {
		if languageCode == "en" || strings.EqualFold(languageCode, voice.Accent) {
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
	if v, ok := nanoVoices[normalized]; ok {
		return v.ID
	}
	if _, ok := hostedVoiceByID(normalized); ok {
		return normalized
	}
	return canonicalSupertonicVoiceID(normalized)
}

// IsRetainedLanguageCode validates a language against the current voice catalog.
func IsRetainedLanguageCode(languageCode string) bool {
	code := strings.ToLower(strings.TrimSpace(languageCode))
	_, ok := supertonicLanguageNames[code]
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
	languageCode = normalizeFilterValue(languageCode)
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
	for _, preferredID := range []string{config.DefaultVoice, "st_m1"} {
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
			id := CanonicalVoiceID(candidates[0])
			consistent := id != ""
			for _, candidate := range candidates[1:] {
				if CanonicalVoiceID(candidate) != id {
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
	if n, ok := nanoVoices[strings.ToLower(strings.TrimSpace(voice.ID))]; ok {
		if voice.Engine != "" && !strings.EqualFold(strings.TrimSpace(voice.Engine), "nano") {
			return nil
		}
		for _, code := range supportedLanguageCodes {
			if strings.EqualFold(strings.TrimSpace(code), "en") {
				if voice.PreviewURL != "" {
					n.PreviewURL = voice.PreviewURL
				}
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
	id := canonicalSupertonicVoiceID(voice.ID)
	if id == "" || (voice.Engine != "" && !strings.EqualFold(strings.TrimSpace(voice.Engine), "hosted") && !strings.EqualFold(strings.TrimSpace(voice.Engine), supertonicEngine)) {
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
		mode.Name = supertonicDisplayName(mode.ID, code, mode.Gender, mode.Name)
		expanded = append(expanded, withVoiceCapabilities(mode))
	}
	return expanded
}

func canonicalSupertonicVoiceID(voiceID string) string {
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
	if name := supertonicLanguageNames[code]; name != "" {
		return name
	}
	return strings.ToUpper(code)
}

func supertonicDisplayName(voiceID, languageCode, gender, fallback string) string {
	parts := strings.Split(strings.TrimPrefix(voiceID, "st_"), "")
	if len(parts) != 2 {
		return fallback
	}

	index := int(parts[1][0] - '1')
	if index < 0 || index > 4 {
		return fallback
	}

	namesByGender := supertonicNativeNames[languageCode]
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
