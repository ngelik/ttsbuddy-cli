package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
)

const SpeechGuide = "https://www.ttsbuddy.com/docs/developers/api-reference#speech-controls"

type SpeechOptions struct {
	Delivery    string            `json:"delivery,omitempty"`
	SpeechEdits []map[string]any  `json:"speech_edits,omitempty"`
	InputFormat string            `json:"input_format,omitempty"`
	Prosody     *RecordingProsody `json:"prosody,omitempty"`
}

type RecordingProsody struct {
	PitchSemitones *float64 `json:"pitch_semitones,omitempty"`
	PitchRange     *float64 `json:"pitch_range,omitempty"`
}

func (s SpeechOptions) Enabled() bool {
	return s.Delivery != "" || len(s.SpeechEdits) > 0 || s.Prosody != nil || s.InputFormat != ""
}

// Hash the wire values before attaching analytics. JSON encoding sorts map
// keys and preserves edit order and the difference between zero and omission.
func GenerateFromSpeech(req SpeakRequest) (string, error) {
	req.ClientContext = nil
	body, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte("ttsbuddy:speech:v1\n"), body...))), nil
}

type SpeechControls struct {
	Profile      string   `json:"profile"`
	Access       string   `json:"access"`
	Delivery     []string `json:"delivery,omitempty"`
	InputFormats []string `json:"input_formats"`
	SpeechEdits  []string `json:"speech_edits"`
}

var deliveryModes = []string{"plain", "auto", "poetry", "dialogue"}
var editTypes = []string{"read_as", "pause", "prosody"}

func KnownDelivery(s string) bool { return slices.Contains(deliveryModes, s) }

func validSubset(values, known []string) bool {
	for i, v := range values {
		if !slices.Contains(known, v) || slices.Contains(values[:i], v) {
			return false
		}
	}
	return true
}

func voiceControls(raw json.RawMessage, wire, lang string) *SpeechControls {
	var c SpeechControls
	if len(raw) == 0 || json.Unmarshal(raw, &c) != nil || c.Access != "authenticated_account_direct_text" ||
		!slices.Contains(c.InputFormats, "text") || !validSubset(c.InputFormats, []string{"text", "ssml"}) ||
		!validSubset(c.Delivery, deliveryModes) || !validSubset(c.SpeechEdits, editTypes) {
		return nil
	}
	if (lang == "en" && c.Profile == "english_speech" && nanoWirePattern.MatchString(wire)) ||
		(lang == "ru" && c.Profile == "russian_speech" && IsRussianVoice(wire)) {
		return &c
	}
	return nil
}

// Only publish bounded evidence. Unknown provider fields, speech arrays and
// unrecognized links must never reach machine output.
type SpeechSummary struct {
	Profile           string            `json:"profile"`
	RequestedDelivery string            `json:"requested_delivery,omitempty"`
	Preparation       string            `json:"preparation"`
	Prepared          *PreparedControls `json:"prepared,omitempty"`
	AvailableDelivery []string          `json:"available_delivery,omitempty"`
	AvailableEdits    []string          `json:"available_edits,omitempty"`
	Discovery         string            `json:"discovery,omitempty"`
	Documentation     string            `json:"documentation,omitempty"`
}

type PreparedControls struct {
	ReadAs  *int  `json:"read_as,omitempty"`
	Pauses  *int  `json:"pauses,omitempty"`
	PauseMS *int  `json:"pause_ms,omitempty"`
	Prosody *bool `json:"prosody,omitempty"`
}

func (s SpeechSummary) valid() bool {
	if (s.Profile != "english_speech" && s.Profile != "russian_speech") ||
		(s.RequestedDelivery != "" && !KnownDelivery(s.RequestedDelivery)) ||
		!validSubset(s.AvailableDelivery, deliveryModes) || !validSubset(s.AvailableEdits, editTypes) ||
		(s.Discovery != "" && s.Discovery != "https://www.ttsbuddy.com/api/v1/voices") ||
		(s.Documentation != "" && s.Documentation != SpeechGuide) {
		return false
	}
	switch s.Preparation {
	case "ordinary", "plain", "no_changes", "guarded_plain":
		return s.Prepared == nil
	case "manual", "prepared":
		p := s.Prepared
		return p == nil || (boundedCount(p.ReadAs, 100) && boundedCount(p.Pauses, 100) && boundedCount(p.PauseMS, 60000))
	}
	return false
}

func boundedCount(n *int, limit int) bool { return n == nil || (*n >= 0 && *n <= limit) }

// An optional malformed hint must not hide an accepted job.
func (m *Meta) UnmarshalJSON(data []byte) error {
	type plain Meta
	wire := struct {
		*plain
		Hints json.RawMessage `json:"speech_controls"`
	}{plain: (*plain)(m)}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	m.SpeechControls = nil
	var summary SpeechSummary
	if len(wire.Hints) > 0 && json.Unmarshal(wire.Hints, &summary) == nil && summary.valid() {
		m.SpeechControls = &summary
	}
	return nil
}
