package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
)

const candidateEnv = "TTSBUDDY_CANDIDATE_AUDIO_ORIGIN"
const candidateMaxBytes = 4 << 20

var candidateTask = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var candidateHost = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*[a-z0-9]$`)
var candidatePath = regexp.MustCompile(`^/api/serverless-candidate/audio/(free|pro|ultimate)/([^/]+)\.mp3\?ticket=[0-9a-f]{64}$`)

var errCandidate = errors.New("invalid isolated candidate configuration or task binding")
var errCandidateAudio = errors.New("candidate audio transfer failed or failed integrity checks")

// CandidateAudioEnabled treats even an empty declared origin as opt-in so
// configuration errors cannot fall back to the legacy download allowlist.
func CandidateAudioEnabled() bool {
	_, ok := os.LookupEnv(candidateEnv)
	return ok
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || origin != "https://"+u.Host || !candidateHost.MatchString(u.Hostname()) || strings.Contains(u.Host, "..") {
		return false
	}
	switch u.Hostname() {
	case "hndrrtessqblbnkimjdw.supabase.co", "ttsbuddy.com", "www.ttsbuddy.com", "api.ttsbuddy.com", "clerk.ttsbuddy.com", "tts.ttsbuddy.com", "tts.api.prod.ttsbuddy.website":
		return false
	}
	return true
}

// CandidateAudioReady reports support only with an explicitly pinned origin.
func CandidateAudioReady() bool { return validOrigin(os.Getenv(candidateEnv)) }

// ValidateCandidateAudio requires the exact task path and one canonical ticket.
// Never include a bearer URL or a parsing error in a displayed error.
func ValidateCandidateAudio(raw, job string) error {
	origin := os.Getenv(candidateEnv)
	if !validOrigin(origin) || !strings.HasPrefix(raw, origin) {
		return errCandidate
	}
	parts := candidatePath.FindStringSubmatch(raw[len(origin):])
	if parts == nil || !candidateTask.MatchString(parts[2]) || parts[2] != job {
		return errCandidate
	}
	return nil
}

func candidateRequest(endpoint, id string) bool {
	return CandidateAudioReady() && endpoint == os.Getenv(candidateEnv)+"/v1/agent-tts" && candidateTask.MatchString(id)
}

var metadataToken = regexp.MustCompile(`^[A-Za-z0-9_.:+-]{1,96}$`)

func publicToken(value string) string {
	if !metadataToken.MatchString(value) || len(value) == 64 || strings.HasPrefix(value, "tts") && len(value) > 40 {
		return ""
	}
	return value
}

// Explicitly project public fields. Bearer links, provider identifiers and
// free-form diagnostics must stay out of the isolated qualification output.
func candidateMetadata(result *TTSResponse) *TTSResponse {
	safe := &TTSResponse{Success: result.Success, Status: result.Status, JobID: result.JobID, RetryAfterSeconds: result.RetryAfterSeconds}
	if result.Audio != nil {
		a := *result.Audio
		a.RenderLanguage, a.EffectiveEngine, a.NativeVoice, a.ModelRevision = "", "", "", ""
		a.Format, a.Voice, a.ExpiresAt = publicToken(a.Format), publicToken(a.Voice), publicToken(a.ExpiresAt)
		a.DurationSource, a.FileSizeSource = publicToken(a.DurationSource), publicToken(a.FileSizeSource)
		safe.Audio = &a
	}
	if result.Billing != nil {
		b := *result.Billing
		b.Mode = publicToken(b.Mode)
		safe.Billing = &b
	}
	if result.Stats != nil {
		s := *result.Stats
		s.DurationSource, s.FileSizeSource = publicToken(s.DurationSource), publicToken(s.FileSizeSource)
		safe.Stats = &s
	}
	if m := result.Meta; m != nil {
		safe.Meta = &Meta{RequestID: publicToken(m.RequestID), APIVersion: publicToken(m.APIVersion), ProcessingTimeMs: m.ProcessingTimeMs, Source: publicToken(m.Source), SourceLanguage: publicToken(m.SourceLanguage), TargetLanguage: publicToken(m.TargetLanguage), Translated: m.Translated}
	}
	if p := result.Progress; p != nil {
		safe.Progress = &Progress{Phase: publicToken(p.Phase), Percent: p.Percent}
	}
	return safe
}

func taskResponse(resp *http.Response, requested, submitted string, metadataOnly bool) (*TTSResponse, int, error) {
	result, status, err := parseJobResponse(resp, requested)
	if !CandidateAudioEnabled() {
		return result, status, err
	}
	// A ticket from an old or misconfigured endpoint is a protocol error.
	// Stop status --watch immediately instead of consuming a ticket per poll.
	if err != nil {
		if errors.Is(err, ErrJobIdentity) || status == 200 || status == 202 {
			return nil, status, ErrJobIdentity
		}
		return nil, status, errCandidate
	}
	if (status != 200 && status != 202) || !candidateTask.MatchString(result.JobID) || submitted == result.JobID {
		return nil, status, ErrJobIdentity
	}
	expectedStatus := os.Getenv(candidateEnv) + "/v1/agent-tts?id=" + result.JobID
	if (result.StatusURL != "" || result.Status == "processing") && result.StatusURL != expectedStatus {
		return nil, status, ErrJobIdentity
	}
	if (metadataOnly || result.Status != "completed") && result.AudioURL != "" {
		return nil, status, ErrJobIdentity
	}
	safe := candidateMetadata(result)
	if result.Status == "failed" || result.Status == "expired" {
		safe.Success = false
		return safe, status, nil
	}
	if !result.Success || (result.Status != "processing" && result.Status != "completed") ||
		(result.Status == "completed" && status != 200) {
		return nil, status, ErrJobIdentity
	}
	if !metadataOnly && result.Status == "completed" {
		if err := ValidateCandidateAudio(result.AudioURL, result.JobID); err != nil {
			return nil, status, ErrJobIdentity
		}
		safe.AudioURL = result.AudioURL
	}
	return safe, status, nil
}

// Redeem once. Isolate the transport from bearer credentials and persistent
// connections. Verify the bounded response before publishing a single byte.
func openCandidateAudio(ctx context.Context, raw string, transport http.RoundTripper) (*http.Response, error) {
	origin := os.Getenv(candidateEnv)
	match := candidatePath.FindStringSubmatch(strings.TrimPrefix(raw, origin))
	if match == nil || ValidateCandidateAudio(raw, match[2]) != nil {
		return nil, errCandidate
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errCandidate
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Accept", "audio/mpeg, audio/mp3")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, errCandidateAudio
	}
	defer func() { _ = resp.Body.Close() }()
	mimeType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || resp.StatusCode != 200 || len(resp.Header.Values("Content-Type")) != 1 || (mimeType != "audio/mpeg" && mimeType != "audio/mp3") ||
		resp.ContentLength <= 0 || resp.ContentLength > candidateMaxBytes || len(resp.TransferEncoding) > 0 ||
		resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Content-Range") != "" ||
		len(resp.Header.Values("X-Tts-Audio-Sha256")) != 1 {
		return nil, errCandidateAudio
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, resp.ContentLength+1))
	sum := sha256.Sum256(data)
	if err != nil || int64(len(data)) != resp.ContentLength || !looksLikeMP3(data) || hex.EncodeToString(sum[:]) != resp.Header.Get("X-Tts-Audio-Sha256") {
		return nil, errCandidateAudio
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, nil
}

// The capture harness subsequently decodes the entire file with FFmpeg.
func looksLikeMP3(data []byte) bool {
	return len(data) >= 4 && (bytes.HasPrefix(data, []byte("ID3")) || (data[0] == 0xff && data[1]&0xe6 == 0xe2))
}
