package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const testTask = "949d7ddb-dda3-4990-8f2a-ba993295da8d"
const testRequest = "372b54dd-3925-45c9-878d-96b37029e295"
const testOrigin = "https://qa.example.test"

var testTicket = testOrigin + "/api/serverless-candidate/audio/free/" + testTask + ".mp3?ticket=" + strings.Repeat("a", 64)

type ticketRoundTrip func(*http.Request) (*http.Response, error)

func (f ticketRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCandidateTicketScope(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	for _, plan := range []string{"free", "pro", "ultimate"} {
		if err := ValidateCandidateAudio(strings.Replace(testTicket, "free", plan, 1), testTask); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{testTicket + "#x", testTicket + "&x=1", testTicket + "?", testTicket[:len(testTicket)-1],
		strings.Replace(testTicket, "free", "admin", 1), strings.Replace(testTicket, "free", "%66ree", 1),
		strings.Replace(testTicket, testTask, testRequest, 1), strings.Replace(testTicket, testOrigin, testOrigin+".evil", 1),
		strings.Replace(testTicket, "https://", "https://user@", 1), strings.Replace(testTicket, "https", "http", 1)} {
		if err := ValidateCandidateAudio(raw, testTask); err == nil || strings.Contains(err.Error(), "ticket=") {
			t.Fatal("accepted invalid URL or leaked ticket")
		}
	}
	for _, origin := range []string{"", "https://www.ttsbuddy.com", "https://clerk.ttsbuddy.com", testOrigin + "/", "http://qa.example.test", "https://user@qa.example.test"} {
		t.Setenv(candidateEnv, origin)
		if !CandidateAudioEnabled() || CandidateAudioReady() {
			t.Fatal("invalid origin enabled")
		}
	}
}

func TestCandidateSingleTransfer(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	for _, scenario := range []string{"ok", "redirect", "expired", "wrong-mime", "short", "oversize", "no-length", "hash", "partial", "encoding", "io", "fake"} {
		t.Run(scenario, func(t *testing.T) {
			count := 0
			transport := ticketRoundTrip(func(req *http.Request) (*http.Response, error) {
				count++
				if req.Method != "GET" || req.URL.String() != testTicket || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" || req.Header.Get("Range") != "" {
					t.Fatal("unsafe request")
				}
				body := "ID3fixture"
				if scenario == "fake" {
					body = "not mp3"
				}
				r := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
				r.Header.Set("Content-Type", "audio/mpeg")
				r.Header.Set("X-Tts-Audio-Sha256", fmt.Sprintf("%x", sha256.Sum256([]byte(body))))
				switch scenario {
				case "redirect":
					r.StatusCode = 307
					r.Header.Set("Location", testTicket)
				case "expired":
					r.StatusCode = 410
				case "wrong-mime":
					r.Header.Set("Content-Type", "text/html")
				case "short":
					r.ContentLength++
				case "oversize":
					r.ContentLength = candidateMaxBytes + 1
				case "no-length":
					r.ContentLength = -1
				case "hash":
					r.Header.Set("X-Tts-Audio-Sha256", strings.Repeat("0", 64))
				case "partial":
					r.Header.Set("Content-Range", "bytes 0-10/20")
				case "encoding":
					r.Header.Set("Content-Encoding", "gzip")
				case "io":
					return nil, errors.New(testTicket)
				}
				return r, nil
			})
			resp, err := openCandidateAudio(context.Background(), testTicket, transport)
			if count != 1 {
				t.Fatal("unexpected request count")
			}
			if scenario == "ok" {
				if err != nil {
					t.Fatal(err)
				}
				body, readErr := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if readErr != nil || string(body) != "ID3fixture" {
					t.Fatal("wrong body")
				}
			} else if err == nil || strings.Contains(err.Error(), "ticket=") || IsRetryableDownloadError(err) {
				t.Fatal("did not fail safely")
			}
		})
	}
}

func TestCandidateTaskIdentity(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	client := NewClient(testOrigin+"/v1/agent-tts", "fixture", "test")
	client.httpClient.Transport = ticketRoundTrip(func(req *http.Request) (*http.Response, error) {
		raw := fmt.Sprintf(`{"success":true,"job_id":%q,"audio_url":%q,"status_url":%q,"status":"completed"}`, testTask, testTicket, testOrigin+"/v1/agent-tts?id="+testTask)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	r, _, err := client.Speak(context.Background(), SpeakRequest{}, testRequest)
	if err != nil || r.JobID != testTask || r.StatusURL != "" {
		t.Fatal("valid candidate response lost")
	}
	if _, _, err := client.Speak(context.Background(), SpeakRequest{}, testTask); err == nil {
		t.Fatal("request used as job")
	}
	if _, _, err := client.GetStatus(context.Background(), testRequest); err == nil {
		t.Fatal("different job accepted")
	}
}

func TestCandidatePublicMetadata(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	v := int64(127)
	apiResult := &TTSResponse{Success: true, Status: "completed", JobID: testTask, StatusURL: testTicket,
		Audio: &AudioInfo{Format: "mp3", Voice: "nano:am_echo", Speed: 1.2, NativeVoice: "private", FileSizeBytes: &v},
		Stats: &Stats{FileSizeBytes: &v}, Billing: &Billing{Mode: "subscription"},
		Meta:     &Meta{RequestID: testRequest, SourceURL: testTicket, Source: "webpage"},
		Progress: &Progress{Phase: "rendering", Message: testTicket},
	}
	got := candidateMetadata(apiResult)
	if got.StatusURL != "" || got.AudioURL != "" || got.Meta.SourceURL != "" || got.Progress.Message != "" || got.Audio.NativeVoice != "" {
		t.Fatal("private metadata exposed")
	}
	if got.Audio.Voice != apiResult.Audio.Voice || got.Billing.Mode != "subscription" || *got.Stats.FileSizeBytes != 127 || got.Meta.RequestID != testRequest || got.Progress.Phase != "rendering" {
		t.Fatal("safe recording metadata dropped")
	}
}

func TestCandidateWrongCatalogRejectedLocally(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	client := NewClient("", "", "test")
	if _, err := client.FetchHostedCatalog(context.Background(), "https://other.example.test"); !errors.Is(err, errCandidate) {
		t.Fatal("catalog origin not bound")
	}
}

func TestCandidatePublicEndpoint(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	for _, endpoint := range []string{"https://other.example.test/v1/agent-tts", testOrigin + "/functions/v1/agent-tts", testOrigin + "/v1/agent-tts?x=1"} {
		if candidateRequest(endpoint, testTask) {
			t.Fatal("accepted a different API endpoint")
		}
	}
	expected := testOrigin + "/v1/agent-tts?id=" + testTask
	for _, url := range []string{expected, "", testTicket, expected + "&x=1", testOrigin + "/v1/agent-tts?id=" + testRequest, "https://other.example.test/v1/agent-tts?id=" + testTask} {
		raw := fmt.Sprintf(`{"success":true,"job_id":%q,"status_url":%q,"status":"processing"}`, testTask, url)
		for _, code := range []int{200, 202} {
			resp := &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(raw))}
			if _, _, err := taskResponse(resp, "", testRequest, false); (err == nil) != (url == expected) {
				t.Fatal("incorrect processing status URL validation")
			}
		}
	}
}

func TestCandidateMetadataOnlyStatus(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	client := NewClient(testOrigin+"/v1/agent-tts", "fixture", "test")
	var reads, minted int
	client.httpClient.Transport = ticketRoundTrip(func(req *http.Request) (*http.Response, error) {
		reads++
		if req.Method != http.MethodGet || req.URL.Query().Get("id") != testTask || req.Header.Get("Authorization") != "Bearer fixture" {
			t.Fatal("incorrect task or owner")
		}
		ticket := ""
		if req.URL.Query().Get("metadata_only") != "true" {
			minted++
			ticket = testTicket
		}
		raw := fmt.Sprintf(`{"success":true,"job_id":%q,"audio_url":%q,"status":"completed"}`, testTask, ticket)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	for i := 0; i < 3; i++ {
		got, _, err := client.GetStatusMetadata(context.Background(), testTask)
		if err != nil || got.AudioURL != "" || got.JobID != testTask || minted != 0 {
			t.Fatal("snapshot requested a credential")
		}
	}
	got, _, err := client.GetStatus(context.Background(), testTask)
	if err != nil || got.AudioURL != testTicket || reads != 4 || minted != 1 {
		t.Fatal("explicit delivery did not request exactly one ticket")
	}
}

func TestMetadataRejectsUnexpectedTicketAndForeignJob(t *testing.T) {
	t.Setenv(candidateEnv, testOrigin)
	for _, tc := range []struct{ job, ticket string }{{testTask, testTicket}, {testRequest, ""}} {
		raw := fmt.Sprintf(`{"success":true,"status":"completed","job_id":%q,"audio_url":%q}`, tc.job, tc.ticket)
		response := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}
		if _, _, err := taskResponse(response, testTask, "", true); !errors.Is(err, ErrJobIdentity) || strings.Contains(err.Error(), "ticket=") {
			t.Fatal("metadata response was not rejected safely")
		}
	}
}
