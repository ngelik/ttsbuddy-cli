package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/spf13/cobra"
)

// Exercise the real text command, including request encoding, without opening
// sockets or touching an installed user's config. The optional input is a
// public V1 snapshot supplied by the release operator, never fetched here.
func TestExplicitSpeechMatrix(t *testing.T) {
	catalog, err := syntheticCatalogWithEnglishEngine("nano")
	if err != nil {
		t.Fatal(err)
	}
	if file := os.Getenv("TTSBUDDY_TEST_PUBLIC_V1_FILE"); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		catalog, err = api.ParseHostedCatalog(data)
		if err != nil || catalog.Revision == "" {
			t.Fatalf("expected versioned catalog: %v", err)
		}
	}
	t.Setenv("TTSBUDDY_CONFIG_DIR", t.TempDir())
	t.Setenv("TTSBUDDY_FORCE_DISCOVERY", "")
	// Suppress --no-download's fixture URLs, including during verbose CI.
	sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	os.Stderr = sink
	defer func() { os.Stderr = oldStderr; _ = sink.Close() }()
	oldTransport, oldCatalog, oldCfg := http.DefaultTransport, liveCatalog, resolvedCfg
	oldVoice, oldLanguage, oldSpeed := speakVoice, speakLanguage, speakSpeed
	oldQuiet, oldDownload := flagQuiet, speakNoDownload
	defer func() {
		http.DefaultTransport, liveCatalog, resolvedCfg = oldTransport, oldCatalog, oldCfg
		speakVoice, speakLanguage, speakSpeed = oldVoice, oldLanguage, oldSpeed
		flagQuiet, speakNoDownload = oldQuiet, oldDownload
	}()
	flagQuiet, speakNoDownload = true, true
	var gets, posts int
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		gets++
		return catalog, nil
	}
	var body, key string
	var start time.Time
	var preparation time.Duration
	withdrawn := false
	http.DefaultTransport = pollTransport(func(r *http.Request) (*http.Response, error) {
		preparation = time.Since(start)
		if r.Method != "POST" || r.URL.String() != config.DefaultAPIURL || r.Header.Get("Authorization") != "Bearer ttsb_fixture_only" {
			t.Fatal("unexpected HTTP request")
		}
		posts++
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body, key = string(data), r.Header.Get("Idempotency-Key")
		if withdrawn {
			return pollingResponse(400, `{"success":false,"error":{"code":"UNSUPPORTED_VOICE","message":"Choose another speaker."}}`, ""), nil
		}
		return pollingResponse(200, `{"success":true,"status":"completed","job_id":"fixture","audio_url":"https://www.ttsbuddy.com/fixture.mp3"}`, ""), nil
	})
	command := func(args []string) *cobra.Command {
		t.Helper()
		c := &cobra.Command{}
		c.SetContext(t.Context())
		c.Flags().StringVar(&speakLanguage, "language", "", "")
		c.Flags().StringVar(&speakVoice, "voice", "", "")
		c.Flags().Float64Var(&speakSpeed, "speed", 0, "")
		controlFlags(c)
		if err := c.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		return c
	}
	speak := func(v api.Voice, text string, speed float64, force bool) (int, error) {
		t.Helper()
		c := command([]string{"--voice", v.ID, "--language", v.LanguageCode, "--speed", strconv.FormatFloat(speed, 'f', -1, 64)})
		resolvedCfg = &config.ResolvedConfig{APIURL: config.DefaultAPIURL, TTSAPIBaseURL: config.DefaultTTSAPIBaseURL, APIKey: "ttsb_fixture_only"}
		mode := ""
		if force {
			mode = "1"
		}
		if err := os.Setenv("TTSBUDDY_FORCE_DISCOVERY", mode); err != nil {
			t.Fatal(err)
		}
		gets, posts = 0, 0
		start = time.Now()
		err := runSpeak(c, []string{text})
		if posts != 1 {
			t.Fatalf("%s/%s: %d submissions, err %v", v.LanguageCode, v.ID, posts, err)
		}
		return gets, err
	}
	var timings, baseline []time.Duration
	languages := map[string]bool{}
	for _, v := range catalog.Voices {
		durations := []int{10, 60}
		if !languages[v.LanguageCode] {
			durations = []int{10, 20, 30, 60, 300, 600}
		}
		languages[v.LanguageCode] = true
		for _, seconds := range durations {
			// Input size proxy only, not a claim about synthesized duration.
			text := strings.Repeat("word ", 2*seconds)
			speed := 1.2
			if seconds == 60 {
				speed = 0.8
				if strings.HasPrefix(v.ID, "voice:") {
					speed = 0.7
				}
			}
			n, err := speak(v, text, speed, true)
			if err != nil || n != 1 {
				t.Fatalf("discovery %s/%s: reads=%d err=%v", v.LanguageCode, v.ID, n, err)
			}
			oldBody, oldKey, oldPreparation := body, key, preparation
			n, err = speak(v, text, speed, false)
			wantReads := 0
			if !api.IsRetainedVoiceLanguagePair(v.ID, v.LanguageCode) {
				wantReads = 1
			}
			if err != nil || n != wantReads || body != oldBody || key == "" || key != oldKey {
				t.Fatalf("%s/%s: reads=%d want=%d err=%v payload match=%t key match=%t", v.LanguageCode, v.ID, n, wantReads, err, body == oldBody, key == oldKey)
			}
			if n == 0 {
				timings = append(timings, preparation)
				baseline = append(baseline, oldPreparation)
			}
		}
	}
	if len(languages) < 32 || len(timings) == 0 {
		t.Fatalf("insufficient coverage: %d languages, %d direct", len(languages), len(timings))
	}
	t.Logf("%d pairs, %d languages, %d eligible preparations", len(catalog.Voices), len(languages), len(timings))
	for name, entries := range map[string][]time.Duration{"pre-parsed catalog": baseline, "direct": timings} {
		slices.Sort(entries)
		t.Logf("in-process %s preflight to POST p50=%v p95=%v", name, entries[len(entries)/2], entries[len(entries)*95/100])
	}
	withdrawn = true
	n, err := speak(api.Voice{ID: "ru_f", LanguageCode: "ru"}, "fixture", 1.2, false)
	var failure *exitError
	if !errors.As(err, &failure) || failure.reason != "VOICE_UNAVAILABLE" || n != 0 {
		t.Fatalf("withdrawal: %v, reads=%d", err, n)
	}
	var request api.SpeakRequest
	if json.Unmarshal([]byte(body), &request) != nil || request.Voice != "ru_f" {
		t.Fatal("replaced withdrawn speaker")
	}

	// Even identical resolved settings must go through discovery when a
	// flag was omitted or speech controls require current capabilities.
	liveCatalog = func(context.Context, string) (*api.HostedCatalog, error) {
		gets++
		return nil, errors.New("offline")
	}
	for _, args := range [][]string{
		{"--language", "ru", "--speed", "1.2"},
		{"--voice", "ru_m", "--speed", "1.2"},
		{"--voice", "ru_m", "--language", "ru"},
		{"--voice", "ru_m", "--language", "ru", "--speed", "1.2", "--delivery", "auto"},
	} {
		c := command(args)
		resolvedCfg.Voice, resolvedCfg.Language, resolvedCfg.Speed = "ru_m", "ru", 1.2
		gets, posts = 0, 0
		if err := runSpeak(c, []string{"fixture"}); err == nil || gets != 1 || posts != 0 {
			t.Fatalf("expected discovery only for %v, reads %d posts %d", args, gets, posts)
		}
	}
}

func TestExplicitSpeechDiscoveryBoundaries(t *testing.T) {
	t.Setenv("TTSBUDDY_FORCE_DISCOVERY", "")
	cfg := config.ResolvedConfig{APIURL: config.DefaultAPIURL, TTSAPIBaseURL: config.DefaultTTSAPIBaseURL}
	for _, tc := range []struct {
		id, lang string
		speed    float64
		direct   bool
	}{
		{"ru_m", "ru", 0.8, true}, {"ru_f", "ru", 1.5, true}, {"ru_f", "ru", 0.7, false},
		{"st_m1", "ru", 1, false}, {"st_m1", "uk", 1, true}, {"m1", "uk", 1, false}, {"st_m1+a", "uk", 1, false},
		{"st_m1", "uk", .7, false}, {"voice:de-de-henrik", "de", .5, false},
		{"st_f3", "it", 1, false}, // dynamic backup only
		{"voice:es-mx-lalo", "es-es", 1, false}, {"voice:es-mx-lalo", "es-mx", 1, false},
		{"voice:es-mx-lalo", "es", 1, true}, {"voice:es-mx-new", "es", 1, false},
		{"voice:en-us-heart", "en", 1, true}, {"nano:af_heart", "en", 1, true},
		{"voice:en-us-adam", "en", .7, true}, {"voice:en-us-adam", "en", .69, false},
		{"voice:en-us-heart", "en-us", 1, false}, {"voice:en-gb-heart", "en", 1, false},
		{"voice:de-de-henrik", "de", .7, true}, {"voice:de-de-henrik", "de", .69, false},
		{"voice:ar-bilal", "ar", .71, true}, {"voice:de-de-henrik", "fi", .7, false},
		{"nano:am_heart", "en", 1, false}, {"nano:am_adam", "de", 1, false},
		{"fake:af_heart", "en", 1, false}, {"VOICE:ES-MX-LALO", "es", 1, false},
	} {
		if got := directSpeechPair(&cfg, tc.id, tc.lang, tc.speed) != ""; got != tc.direct {
			t.Errorf("%+v got %t", tc, got)
		}
	}
	for _, speed := range []float64{math.NaN(), math.Inf(1), 0, 1.6} {
		if validateSpeechSpeed(speed) == nil {
			t.Errorf("accepted speed %v", speed)
		}
	}
	custom := cfg
	custom.APIURL = "https://example.invalid/v1/agent-tts"
	if directSpeechPair(&custom, "ru_m", "ru", 1) != "" {
		t.Fatal("custom API must use discovery")
	}
	custom = cfg
	custom.TTSAPIBaseURL = "https://example.invalid"
	if directSpeechPair(&custom, "ru_m", "ru", 1) != "" {
		t.Fatal("custom catalog must use discovery")
	}
	t.Setenv("TTSBUDDY_CANDIDATE_AUDIO_ORIGIN", "")
	if directSpeechPair(&cfg, "ru_m", "ru", 1) != "" {
		t.Fatal("candidate must use discovery")
	}
}
