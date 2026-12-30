package cmd

import (
	"encoding/json"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/spf13/cobra"
)

func controlFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.String("delivery", "", "plain, auto, poetry or dialogue for supported English and Russian account text")
	f.String("speech-edits", "", "JSON array file with pronunciation, pause or sentence prosody edits")
	f.String("input-format", "", "text or restricted ssml (use --raw for SSML in Markdown files)")
	f.Float64("pitch", 0, "recording pitch shift in semitones")
	f.Float64("pitch-range", 1, "recording pitch range multiplier")
}

func speechOptions(cmd *cobra.Command, markdownFile bool) (api.SpeechOptions, error) {
	f := cmd.Flags()
	var s api.SpeechOptions
	if f.Changed("delivery") {
		s.Delivery, _ = f.GetString("delivery")
		if !api.KnownDelivery(s.Delivery) {
			return s, speechUsage("--delivery must be plain, auto, poetry or dialogue")
		}
	}
	if f.Changed("input-format") {
		s.InputFormat, _ = f.GetString("input-format")
		if s.InputFormat != "text" && s.InputFormat != "ssml" {
			return s, speechUsage("--input-format must be text or ssml")
		}
	}
	if f.Changed("pitch") || f.Changed("pitch-range") {
		s.Prosody = &api.RecordingProsody{}
		if f.Changed("pitch") {
			v, _ := f.GetFloat64("pitch")
			s.Prosody.PitchSemitones = &v
		}
		if f.Changed("pitch-range") {
			v, _ := f.GetFloat64("pitch-range")
			s.Prosody.PitchRange = &v
		}
	}
	edits, ssml := f.Changed("speech-edits"), s.InputFormat == "ssml"
	if s.Delivery != "" && (edits || ssml || s.Prosody != nil) {
		return s, speechUsage("omit --delivery when supplying edits, pitch or SSML")
	}
	if edits && ssml {
		return s, speechUsage("choose either --speech-edits or SSML")
	}
	if markdownFile && (edits || ssml) {
		return s, speechUsage("use --raw to preserve Markdown file edit offsets or SSML")
	}
	if edits {
		path, _ := f.GetString("speech-edits")
		if path == "" || path == "-" {
			return s, speechUsage("--speech-edits requires a JSON file path")
		}
		raw, _, _, err := readInput(nil, path)
		if err != nil {
			return s, err
		}
		if !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &s.SpeechEdits) != nil || len(s.SpeechEdits) < 1 || len(s.SpeechEdits) > 100 {
			return s, speechUsage("--speech-edits requires a JSON array of 1 to 100 edits")
		}
	}
	return s, nil
}

func speechUnavailable() error {
	return cliError(2, "speech controls unavailable for this selection. Check ttsbuddy capabilities --json.", "SPEECH_EDITS_UNAVAILABLE", "Choose a supported account voice with ttsbuddy capabilities --json.", false)
}

// Validate against the exact catalog row selected for this request. The
// server owns pronunciation variants and sentence boundaries.
func checkControls(s api.SpeechOptions, v api.Voice, speed float64, defaulted bool) error {
	if !s.Enabled() {
		return nil
	}
	c := v.SpeechControls
	if c == nil || (s.Delivery != "" && !slices.Contains(c.Delivery, s.Delivery)) ||
		(s.InputFormat != "" && !slices.Contains(c.InputFormats, s.InputFormat)) ||
		(s.Prosody != nil && !slices.Contains(c.SpeechEdits, "prosody")) {
		return speechUnavailable()
	}
	if v.LanguageCode == "en" && defaulted && s.Delivery == "" && (len(s.SpeechEdits) > 0 || s.InputFormat == "ssml" || s.Prosody != nil) {
		return speechUsage("English manual controls require an explicit --voice and --language en. See ttsbuddy capabilities --language en.")
	}
	minSpeed, maxShift, minRange, maxRange := 0.7, 1.0, 0.8, 1.2
	if v.LanguageCode == "ru" {
		minSpeed, maxShift, minRange, maxRange = 0.8, 2, 0.75, 1.25
	}
	if !(speed >= minSpeed && speed <= 1.5) {
		return speechUsage("speech controls require --speed between %g and 1.5", minSpeed)
	}
	if p := s.Prosody; p != nil {
		if p.PitchSemitones != nil && !withinPitch(*p.PitchSemitones, -maxShift, maxShift) {
			return speechUsage("--pitch must be between -%g and %g with at most two decimals", maxShift, maxShift)
		}
		if p.PitchRange != nil && !withinPitch(*p.PitchRange, minRange, maxRange) {
			return speechUsage("--pitch-range must be between %g and %g with at most two decimals", minRange, maxRange)
		}
	}
	for _, e := range s.SpeechEdits {
		kind, _ := e["type"].(string)
		if !slices.Contains(c.SpeechEdits, kind) {
			return speechUsage("choose an edit type listed by ttsbuddy capabilities")
		}
	}
	return nil
}

func withinPitch(x, minValue, maxValue float64) bool {
	return x >= minValue && x <= maxValue && math.Abs(x*100-math.Round(x*100)) < 1e-9
}
