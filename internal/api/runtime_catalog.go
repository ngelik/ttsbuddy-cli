package api

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

var (
	errRuntimeCatalog  = errors.New("invalid hosted voice catalog")
	revisionPattern    = regexp.MustCompile(`^[a-f0-9]{64}$`)
	languagePattern    = regexp.MustCompile(`^[a-z]{2,3}$`)
	localePattern      = regexp.MustCompile(`^[a-z]{2,3}(?:-[a-z]{2})?$`)
	speakerPattern     = regexp.MustCompile(`^voice:[a-z]{2,3}(?:-[a-z0-9]+)+$`)
	samplePattern      = regexp.MustCompile(`^/audio/samples/[a-zA-Z0-9_-]{1,128}\.mp3(?:\?v=[a-f0-9]{8,64})?$`)
	nanoWirePattern    = regexp.MustCompile(`^nano:([ab])([fm])_([a-z0-9]+)$`)
	nanoPreviewPattern = regexp.MustCompile(`^(?:https://www\.ttsbuddy\.com)?/audio/nano-edge/[a-f0-9]{40,64}/[a-z0-9_]+\.mp3$`)
)

func nanoIdentity(wire string) (id, locale, gender string) {
	parts := nanoWirePattern.FindStringSubmatch(wire)
	if parts == nil || len(wire) > 96 {
		return "", "", ""
	}
	locale = "en-us"
	if parts[1] == "b" {
		locale = "en-gb"
	}
	return "voice:" + locale + "-" + parts[3], locale, parts[2]
}

func validLabel(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 256 && !strings.ContainsAny(value, "<>\\") && strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) < 0
}

func runtimeVoice(row catalogRow) (Voice, string, error) {
	var v Voice
	data, err := json.Marshal(row)
	// Decode optional controls separately so invalid hints cannot hide a voice.
	input := struct {
		*Voice
		Controls json.RawMessage `json:"speech_controls"`
	}{Voice: &v}
	if err != nil || json.Unmarshal(data, &input) != nil {
		return Voice{}, "", errRuntimeCatalog
	}
	wire := rowValue[string](row, "code")
	lang := normalizeFilterValue(v.LanguageCode)
	locale := strings.ReplaceAll(normalizeFilterValue(v.LocaleCode), "_", "-")
	base, _, _ := strings.Cut(locale, "-")
	if wire == "" || len(wire) > 96 || !languagePattern.MatchString(lang) || !localePattern.MatchString(locale) || base != lang ||
		!validLabel(v.Name) || !validLabel(v.Language) || (v.Accent != "" && !validLabel(v.Accent)) ||
		(!strings.EqualFold(v.Gender, "male") && !strings.EqualFold(v.Gender, "female") && !strings.EqualFold(v.Gender, "neutral")) {
		return Voice{}, "", errRuntimeCatalog
	}
	for _, key := range []string{"id", "voice_id"} {
		if alias, ok := row[key]; ok && string(alias) != "null" && rowValue[string](row, key) != wire {
			return Voice{}, "", errRuntimeCatalog
		}
	}
	if _, ok := row["supported_language_codes"]; ok {
		supported := rowValue[[]string](row, "supported_language_codes")
		if len(supported) != 1 || normalizeFilterValue(supported[0]) != lang {
			return Voice{}, "", errRuntimeCatalog
		}
	}
	v.LanguageCode, v.LocaleCode, v.ID, v.IsDefault = lang, locale, wire, false
	switch {
	case IsRussianVoice(wire):
		if lang != "ru" || v.Engine != "hosted" {
			return Voice{}, "", errRuntimeCatalog
		}
	case v.Engine == "nano" && lang == "en":
		id, expectedLocale, gender := nanoIdentity(wire)
		if locale != expectedLocale || !strings.EqualFold(gender, v.Gender[:1]) {
			return Voice{}, "", errRuntimeCatalog
		}
		v.ID, v.Engine = id, "hosted"
	case v.Engine != "hosted":
		return Voice{}, "", errRuntimeCatalog
	case speakerPattern.MatchString(wire):
		if !strings.HasPrefix(wire, "voice:"+locale+"-") {
			return Voice{}, "", errRuntimeCatalog
		}
	case canonicalHostedStyleVoiceID(wire) != wire || locale != lang || lang == "en" || lang == "ru":
		return Voice{}, "", errRuntimeCatalog
	}
	// Never publish provider paths, model digests or arbitrary origins.
	if v.PreviewURL != "" && !samplePattern.MatchString(v.PreviewURL) {
		if lang != "en" {
			return Voice{}, "", errRuntimeCatalog
		}
		neutral := "/audio/voices/" + strings.TrimPrefix(v.ID, "voice:"+locale+"-") + ".mp3"
		if v.PreviewURL != neutral && v.PreviewURL != "https://www.ttsbuddy.com"+neutral && !nanoPreviewPattern.MatchString(v.PreviewURL) {
			return Voice{}, "", errRuntimeCatalog
		}
		v.PreviewURL = "https://www.ttsbuddy.com" + neutral
	}
	defaults := withVoiceCapabilities(v)
	if v.MinSpeed == nil {
		v.MinSpeed = defaults.MinSpeed
	}
	// The hosted catalog can serve clients that support up to 3x.
	// Keep the intersection with the agent API speed range.
	if v.MaxSpeed == nil || (*v.MaxSpeed > AcceptedSpeedMax && *v.MaxSpeed <= 3) {
		v.MaxSpeed = defaults.MaxSpeed
	}
	if row["speeds"] != nil {
		if len(v.Speeds) == 0 || len(v.Speeds) > 32 {
			return Voice{}, "", errRuntimeCatalog
		}
		for i, speed := range v.Speeds {
			if speed < *v.MinSpeed || speed > *v.MaxSpeed || slices.Contains(v.Speeds[:i], speed) {
				return Voice{}, "", errRuntimeCatalog
			}
		}
		if v.RecommendedSpeed != nil && !slices.Contains(v.Speeds, *v.RecommendedSpeed) {
			return Voice{}, "", errRuntimeCatalog
		}
	}
	if v.RecommendedSpeed == nil {
		recommended := min(*v.MaxSpeed, max(*v.MinSpeed, *defaults.RecommendedSpeed))
		if len(v.Speeds) != 0 && !slices.Contains(v.Speeds, recommended) {
			recommended = v.Speeds[0]
		}
		v.RecommendedSpeed = &recommended
	}
	if *v.MinSpeed < *defaults.MinSpeed || *v.MaxSpeed > AcceptedSpeedMax || *v.MinSpeed > *v.RecommendedSpeed || *v.RecommendedSpeed > *v.MaxSpeed {
		return Voice{}, "", errRuntimeCatalog
	}
	v.SpeechControls = voiceControls(input.Controls, wire, lang)
	return v, wire, nil
}

// parseRuntimeCatalog validates complete, versioned snapshots independently of
// the frozen offline inventory. The revision is an opaque server identifier.
func parseRuntimeCatalog(rows []catalogRow, revision string, defaults map[string]json.RawMessage, localeDefaults map[string]string) (*HostedCatalog, error) {
	if !revisionPattern.MatchString(revision) {
		return nil, errRuntimeCatalog
	}
	catalog := &HostedCatalog{Revision: revision, English: EnglishPaused, LanguageDefaults: map[string]Voice{}, submissionIDs: map[string]string{}}
	catalog.LocaleDefaults = map[string]Voice{}
	normalizedLocales := make(map[string]string, len(localeDefaults))
	for key, id := range localeDefaults {
		code := strings.ReplaceAll(normalizeFilterValue(key), "_", "-")
		if _, exists := normalizedLocales[code]; exists {
			return nil, errRuntimeCatalog
		}
		normalizedLocales[code] = id
	}
	locales := map[string]bool{}
	pairs := map[string]bool{}
	languages := map[string]bool{}
	for _, row := range rows {
		v, wire, err := runtimeVoice(row)
		if err != nil || pairs[v.LanguageCode+":"+v.ID] {
			return nil, errRuntimeCatalog
		}
		pairs[v.LanguageCode+":"+v.ID] = true
		languages[v.LanguageCode] = true
		if v.LanguageCode == "en" {
			catalog.English = EnglishNamed
		}
		catalog.submissionIDs[v.ID] = wire
		catalog.submissionIDs[wire] = wire

		var preferred string
		if json.Unmarshal(defaults[v.LanguageCode], &preferred) != nil {
			return nil, errRuntimeCatalog
		}
		if preferred == wire || preferred == v.ID {
			v.IsDefault = true
			catalog.LanguageDefaults[v.LanguageCode] = v
		}
		locales[v.LocaleCode] = true
		if preferred := normalizedLocales[v.LocaleCode]; preferred == wire || preferred == v.ID {
			catalog.LocaleDefaults[v.LocaleCode] = v
		}
		catalog.Voices = append(catalog.Voices, v)
	}
	if localeDefaults != nil && (len(localeDefaults) != len(locales) || len(catalog.LocaleDefaults) != len(locales)) {
		return nil, errRuntimeCatalog
	}
	if len(defaults) != len(languages) || len(catalog.LanguageDefaults) != len(languages) {
		return nil, errRuntimeCatalog
	}
	return catalog, nil
}

// PublicSelection resolves both current public IDs and exact server wire IDs.
// A retired or unknown wire prefix never authorizes a matching speaker suffix.
func (catalog *HostedCatalog) PublicSelection(selected string) string {
	if catalog == nil {
		return ""
	}
	selected = strings.TrimSpace(selected)
	for _, v := range catalog.Voices {
		if strings.EqualFold(v.ID, selected) || catalog.submissionIDs[v.ID] == selected && selected != "" {
			return v.ID
		}
	}
	if style := canonicalHostedStyleVoiceID(selected); style != "" {
		for _, v := range catalog.Voices {
			if v.ID == style {
				return style
			}
		}
	}
	return ""
}

func (catalog *HostedCatalog) DefaultForLanguage(language string) (Voice, bool) {
	code := config.NormalizeLanguageCode(language)
	base, _, _ := strings.Cut(code, "-")
	if v, ok := catalog.LocaleDefaults[code]; ok && base != code {
		return v, true
	}
	if v, ok := catalog.LanguageDefaults[base]; ok && (code == base || v.LocaleCode == code) {
		for _, row := range catalog.Voices {
			if row.LanguageCode == base && row.ID == v.ID {
				return row, true
			}
		}
	}
	return RecommendedVoice(FilterVoices(catalog.Voices, code, ""))
}
