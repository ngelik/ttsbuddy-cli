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
	return !oneOf(u.Hostname(), "hndrrtessqblbnkimjdw.supabase.co", "ttsbuddy.com", "www.ttsbuddy.com",
		"api.ttsbuddy.com", "clerk.ttsbuddy.com", "tts.ttsbuddy.com", "tts.api.prod.ttsbuddy.website")
}

// CandidateAudioReady reports support only with an explicitly pinned origin.
func CandidateAudioReady() bool { return validOrigin(os.Getenv(candidateEnv)) }

// The bearer URL must bind one ticket to exactly one task. Never echo the URL.
func candidateAudioTask(raw string) string {
	origin := os.Getenv(candidateEnv)
	path, ok := strings.CutPrefix(raw, origin)
	if !ok || !validOrigin(origin) {
		return ""
	}
	match := candidatePath.FindStringSubmatch(path)
	if match == nil || !candidateTask.MatchString(match[2]) {
		return ""
	}
	return match[2]
}

func ValidateCandidateAudio(raw, job string) error {
	if job == "" || candidateAudioTask(raw) != job {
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

func filterTokens(fields ...*string) {
	for _, field := range fields {
		*field = publicToken(*field)
	}
}

// Only public fields may survive. In particular, never emit diagnostics or links.
func candidateMetadata(r *TTSResponse) *TTSResponse {
	out := &TTSResponse{Success: r.Success, Status: r.Status, JobID: r.JobID, RetryAfterSeconds: r.RetryAfterSeconds}
	if r.Audio != nil {
		a := *r.Audio
		a.RenderLanguage, a.EffectiveEngine, a.NativeVoice, a.ModelRevision = "", "", "", ""
		filterTokens(&a.Format, &a.Voice, &a.ExpiresAt, &a.DurationSource, &a.FileSizeSource)
		out.Audio = &a
	}
	if r.Billing != nil {
		b := *r.Billing
		b.Mode = publicToken(b.Mode)
		out.Billing = &b
	}
	if r.Stats != nil {
		s := *r.Stats
		filterTokens(&s.DurationSource, &s.FileSizeSource)
		out.Stats = &s
	}

	if r.Meta != nil {
		m := *r.Meta
		m.SourceURL = ""
		filterTokens(&m.RequestID, &m.APIVersion, &m.Source, &m.SourceLanguage, &m.TargetLanguage)
		out.Meta = &m
	}
	if p := r.Progress; p != nil {
		out.Progress = &Progress{Phase: publicToken(p.Phase), Percent: p.Percent}
	}
	return out
}

func taskResponse(resp *http.Response, requested, submitted string, metadataOnly bool) (*TTSResponse, int, error) {
	r, status, err := parseJobResponse(resp, requested)
	if !CandidateAudioEnabled() {
		return r, status, err
	}

	accepted := oneOf(status, 200, 202)
	if !accepted && err != nil && !errors.Is(err, ErrJobIdentity) {
		return nil, status, errCandidate
	}
	if !accepted || err != nil || !candidateTask.MatchString(r.JobID) || submitted == r.JobID {
		return nil, status, ErrJobIdentity
	}
	// Require the pinned status URL for processing and allow a ticket only for full completion.
	expected := os.Getenv(candidateEnv) + "/v1/agent-tts?id=" + r.JobID
	processing := r.Status == "processing"
	complete := r.Status == "completed" && status == 200
	failed := oneOf(r.Status, "failed", "expired")
	ticket := complete && !metadataOnly
	if (processing || r.StatusURL != "") && r.StatusURL != expected ||
		!failed && (!r.Success || !processing && !complete) {
		return nil, status, ErrJobIdentity
	}
	if ticket && ValidateCandidateAudio(r.AudioURL, r.JobID) != nil || !ticket && r.AudioURL != "" {
		return nil, status, ErrJobIdentity
	}
	safe := candidateMetadata(r)
	safe.Success = !failed
	if ticket {
		safe.AudioURL = r.AudioURL
	}
	return safe, status, nil
}

// Redeem once, checking the entire body before exposing any bytes.
func openCandidateAudio(ctx context.Context, raw string, transport http.RoundTripper) (*http.Response, error) {
	if candidateAudioTask(raw) == "" {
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
	defer closeBody(resp.Body)
	h, n := resp.Header, resp.ContentLength
	mimeType, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	const digest = "X-Tts-Audio-Sha256"
	if err != nil || resp.StatusCode != 200 || len(h.Values("Content-Type")) != 1 ||
		!oneOf(mimeType, "audio/mpeg", "audio/mp3") || n <= 0 || n > candidateMaxBytes ||
		len(resp.TransferEncoding) > 0 || h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" ||
		len(h.Values(digest)) != 1 {
		return nil, errCandidateAudio
	}
	data, err := readBounded(resp.Body, n)
	sum := sha256.Sum256(data)
	if err != nil || int64(len(data)) != n || !looksLikeMP3(data) || hex.EncodeToString(sum[:]) != h.Get(digest) {
		return nil, errCandidateAudio
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, nil
}

// The capture harness subsequently decodes the entire file with FFmpeg.
func looksLikeMP3(data []byte) bool {
	return len(data) >= 4 && (bytes.HasPrefix(data, []byte("ID3")) || (data[0] == 0xff && data[1]&0xe6 == 0xe2))
}
