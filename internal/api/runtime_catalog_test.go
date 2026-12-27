package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRuntimeCatalogValidation(t *testing.T) {
	const id = "voice:ga-ie-aoife"
	for _, tc := range []string{"valid", "count", "duplicate", "bad schema", "bad revision", "missing default", "wrong default", "wrong locale", "unsafe preview", "foreign preview", "control", "mismatched alias", "mismatched languages", "bad speed", "retired Russian", "unrelated engine"} {
		t.Run(tc, func(t *testing.T) {
			row := map[string]any{"code": id, "name": "Aoife", "language": "Irish", "gender": "female", "language_code": "ga", "locale_code": "GA_ie", "engine": "hosted", "preview_url": "/audio/samples/ga-ie-aoife.mp3"}
			envelope := map[string]any{"schema_version": 1, "catalog_revision": strings.Repeat("b", 64), "total_count": 1, "voices": []any{row}, "language_defaults": map[string]string{"ga": id}}
			switch tc {
			case "count":
				envelope["total_count"] = 2
			case "duplicate":
				envelope["total_count"] = 2
				envelope["voices"] = []any{row, row}
			case "bad schema":
				envelope["schema_version"] = 2
			case "bad revision":
				envelope["catalog_revision"] = "abc"
			case "missing default":
				delete(envelope, "language_defaults")
			case "wrong default":
				envelope["language_defaults"] = map[string]string{"ga": "voice:ga-ie-liam"}
			case "wrong locale":
				envelope["locale_defaults"] = map[string]string{"ga-us": id}
			case "unsafe preview":
				row["preview_url"] = "/audio/samples/../a.mp3"
			case "foreign preview":
				row["preview_url"] = "https://attacker.invalid/a.mp3"
			case "control":
				row["name"] = "\x1b[2J"
			case "mismatched alias":
				row["voice_id"] = "st_m1"
			case "mismatched languages":
				row["supported_language_codes"] = []string{"ru"}
			case "bad speed":
				row["min_speed"] = 1.6
			case "retired Russian":
				row["code"] = "st_m1"
				row["language_code"] = "ru"
				row["locale_code"] = "ru"
				envelope["language_defaults"] = map[string]string{"ru": "st_m1"}
			case "unrelated engine":
				row["engine"] = "invalid"
			}
			raw, err := json.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ParseHostedCatalog(raw)
			if (err == nil) != (tc == "valid") {
				t.Fatalf("unexpected parse result: %v", err)
			}
		})
	}
}

func TestRuntimeCatalogKeepsPrivateSubmissionIDsOutOfDiscovery(t *testing.T) {
	const wire = "nano:af_heart"
	const public = "voice:en-us-heart"
	row := map[string]any{"code": wire, "name": "Updated label", "language": "English", "gender": "female", "language_code": "en", "locale_code": "en-us", "engine": "nano", "preview_url": "https://www.ttsbuddy.com/audio/nano-edge/" + strings.Repeat("a", 40) + "/af_heart.mp3"}
	raw, err := json.Marshal(map[string]any{"schema_version": 1, "catalog_revision": strings.Repeat("b", 64), "total_count": 1, "voices": []any{row}, "language_defaults": map[string]string{"en": wire}})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ParseHostedCatalog(raw)
	if err != nil {
		t.Fatal(err)
	}
	choice, ok := catalog.DefaultForLanguage("en")
	if !ok || choice.ID != public || choice.Name != "Updated label" || choice.PreviewURL != "https://www.ttsbuddy.com/audio/voices/heart.mp3" || catalog.SubmissionVoiceID(public) != wire {
		t.Fatalf("unexpected English discovery: %+v", choice)
	}
}
