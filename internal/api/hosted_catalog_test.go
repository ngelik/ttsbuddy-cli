package api

import (
	"encoding/json"
	"testing"
)

func TestHostedCatalogValidatesEnglishDefaultAgainstExactLiveIDs(t *testing.T) {
	rows := legacyEnglishFixtures("Fixture", "fixture")
	for _, tc := range []struct {
		id    string
		valid bool
	}{
		{"Fixture:af_heart", true},
		{"voice:en-us-heart", true},
		{"invalid:af_heart", false},
		{"fixture:af_heart", false},
	} {
		raw, err := json.Marshal(map[string]any{
			"voices": rows, "total_count": len(rows),
			"language_defaults": map[string]Voice{"en": {ID: tc.id}},
		})
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := ParseHostedCatalog(raw)
		if (err == nil) != tc.valid {
			t.Errorf("default %q: valid=%v, err=%v", tc.id, tc.valid, err)
		}
		if err == nil && catalog.LanguageDefaults["en"].ID != "voice:en-us-heart" {
			t.Errorf("default %q should normalize to its public ID", tc.id)
		}
	}
}

func TestHostedCatalogPreservesNeutralWireSpelling(t *testing.T) {
	rows := FilterVoices(CuratedVoices(), "en", "")
	for i := range rows {
		if rows[i].ID == "voice:en-us-heart" {
			rows[i].ID = "Voice:en-US-Heart"
		}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ParseHostedCatalog(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := catalog.SubmissionVoiceID("voice:en-us-heart"); got != "Voice:en-US-Heart" {
		t.Fatalf("neutral ID lost catalog spelling: %q", got)
	}
}
