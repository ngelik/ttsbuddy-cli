package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

type Client struct {
	httpClient                                *http.Client
	apiURL, apiKey, version, executionContext string
}

func NewClient(apiURL, apiKey, version string) *Client {
	return NewClientWithExecutionContext(apiURL, apiKey, version, "unknown")
}

func NewClientWithExecutionContext(apiURL, apiKey, version, executionContext string) *Client {
	if !strings.ContainsAny(apiURL, "?#") {
		apiURL = strings.TrimRight(apiURL, "/")
	}
	return &Client{newAPIHTTPClient(apiURL), apiURL, apiKey, version, executionContext}
}

func stopRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func newAPIHTTPClient(apiURL string) *http.Client {
	origin := apiOrigin(apiURL)
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		switch {
		case CandidateAudioEnabled():
			return http.ErrUseLastResponse
		case len(via) >= 10:
			return errors.New("too many API redirects")
		case !sameOrigin(req.URL, origin):
			return fmt.Errorf("refusing cross-origin API redirect to %s", req.URL.Redacted())
		}
		// A redirect may change routing but must preserve the requested job.
		first := via[0]
		if id := first.URL.Query().Get("id"); first.Method == http.MethodGet && id != "" {
			q, err := url.ParseQuery(req.URL.RawQuery)
			if err != nil || len(q["id"]) != 1 || q.Get("id") != id {
				return ErrJobIdentity
			}
		}
		return nil
	}}
}

func apiOrigin(rawURL string) *url.URL {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}
}

func sameOrigin(a, b *url.URL) bool {
	return a != nil && b != nil && strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

var (
	ErrJobEndpoint = errors.New("invalid job API endpoint")
	ErrJobIdentity = errors.New("invalid job identity in API response")
)

// The configured endpoint may carry routing parameters, but the job ID
// belongs to the operation. Never silently discard a malformed query.
func (c *Client) jobEndpoint(jobID string) (string, error) {
	u, err := url.Parse(c.apiURL)
	if err != nil || u.Scheme == "" || u.Host == "" || strings.Contains(c.apiURL, "#") {
		return "", ErrJobEndpoint
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Has("id") {
		return "", ErrJobEndpoint
	}
	if jobID != "" {
		q.Set("id", jobID)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

// POST establishes the ID. Every subsequent result must name that exact job,
// including processing and terminal failures returned with HTTP 200.
func parseJobResponse(resp *http.Response, requested string) (*TTSResponse, int, error) {
	r, status, err := parseResponse(resp)
	var badType *json.UnmarshalTypeError
	if errors.As(err, &badType) && badType.Field == "job_id" ||
		err == nil && (strings.TrimSpace(r.JobID) == "" || strings.HasPrefix(r.JobID, "-") ||
			requested != "" && requested != r.JobID) {
		return nil, status, ErrJobIdentity
	}
	// Neither transport nor JSON may shorten the other polling floor.
	// Keep generic error parsing and submission retries unchanged.
	if r != nil {
		if status == http.StatusAccepted || (requested != "" && status >= 400) {
			r.mergeRetryHeaders(resp.Header)
		}
		if requested == "" {
			r.Poll = nil // Only a status GET can adjust backoff.
		}
	}
	return r, status, err
}

func (r *TTSResponse) mergeRetryHeaders(headers http.Header) {
	for _, raw := range headers.Values("Retry-After") {
		if floor, ok := parseRetryAfter(raw, time.Now().UTC()); ok {
			r.raisePollFloor(floor)
		} else if r.PollV3 || r.Poll != nil && r.Poll.V3Seconds > 0 {
			// An unknown cooldown invalidates only the optional hint.
			r.PollV3, r.Poll = false, nil
			r.raisePollFloor(5)
		}
	}
}

func closeBody(body io.ReadCloser) { _ = body.Close() }

// Read the extra byte to detect truncation.
func readBounded(body io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(body, limit+1))
}

func jsonBody(v any) (io.Reader, error) {
	if v == nil {
		return nil, nil
	}
	data, err := json.Marshal(v)
	return bytes.NewReader(data), err
}

func bearerRequest(ctx context.Context, method, endpoint string, body io.Reader,
	bearer, version string,
) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("User-Agent", "ttsbuddy-cli/"+version)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	return req, err
}

func (c *Client) Speak(ctx context.Context, req SpeakRequest, key string) (*TTSResponse, int, error) {
	if CandidateAudioEnabled() && !candidateRequest(c.apiURL, key) {
		return nil, 0, ErrJobEndpoint
	}
	mode := ordinaryStatus
	if c.apiURL == config.DefaultAPIURL && req.Source == "" && !req.Enabled() &&
		!CandidateAudioEnabled() && os.Getenv("TTSBUDDY_REPLAY_ONLY") != "true" &&
		os.Getenv("TTSBUDDY_DISABLE_ADAPTIVE_V3") == "" {
		mode = adaptiveStatus
	}
	return c.agentRequest(ctx, &req, key, "", mode)
}

type statusMode uint8

const (
	ordinaryStatus statusMode = iota
	metadataStatus
	phononStatus
	adaptiveStatus
)

// GetSpeakStatus negotiates a scheduling hint for one active text submission.
// Resume, metadata and download recovery calls use the ordinary status methods.
func (c *Client) GetSpeakStatus(ctx context.Context, id string) (*TTSResponse, int, error) {
	return c.getStatus(ctx, id, phononStatus)
}

// GetAdaptiveStatus follows a fresh, explicitly negotiated adaptive-v3 receipt.
func (c *Client) GetAdaptiveStatus(ctx context.Context, id string) (*TTSResponse, int, error) {
	return c.getStatus(ctx, id, adaptiveStatus)
}

func (c *Client) GetStatus(ctx context.Context, id string) (*TTSResponse, int, error) {
	return c.getStatus(ctx, id, ordinaryStatus)
}

func (c *Client) GetStatusMetadata(ctx context.Context, id string) (*TTSResponse, int, error) {
	return c.getStatus(ctx, id, metadataStatus)
}

func (c *Client) getStatus(ctx context.Context, id string, mode statusMode) (*TTSResponse, int, error) {
	if CandidateAudioEnabled() && !candidateRequest(c.apiURL, id) {
		return nil, 0, ErrJobEndpoint
	}
	if strings.TrimSpace(id) == "" {
		return nil, 0, ErrJobIdentity
	}
	return c.agentRequest(ctx, nil, "", id, mode)
}

// VerifyCredential deliberately omits the job ID so the probe cannot create work.
func (c *Client) VerifyCredential(ctx context.Context) (*TTSResponse, int, error) {
	return c.agentRequest(ctx, nil, "", "", ordinaryStatus)
}

func (c *Client) agentRequest(ctx context.Context, input *SpeakRequest,
	key, id string, mode statusMode,
) (*TTSResponse, int, error) {
	method, timeout := http.MethodGet, 15*time.Second
	var guard, value string
	if input != nil {
		method, timeout = http.MethodPost, 30*time.Second
		// Release probes must never downgrade a replay to paid synthesis
		// on an older server. PUT is rejected by pre-delivery handlers.
		limit := os.Getenv("TTSBUDDY_ACCEPTANCE_MAX_MINUTES")
		switch os.Getenv("TTSBUDDY_REPLAY_ONLY") {
		case "true":
			if limit != "" {
				return nil, 0, ErrJobEndpoint
			}
			method, guard, value = http.MethodPut, "X-TTSBuddy-Replay-Only", "true"
		case "", "false":
			if limit != "" {
				if limit != "0.2" && limit != "1.5" {
					return nil, 0, ErrJobEndpoint
				}
				guard, value = "X-TTSBuddy-Max-Minutes", limit
			}
		default:
			return nil, 0, ErrJobEndpoint
		}
		if guard != "" && !strings.HasPrefix(key, "accept-test-") {
			return nil, 0, ErrJobEndpoint
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	label := "request"
	probe := input == nil && id == ""
	var body io.Reader
	if probe {
		label = "credential verification request"
	} else if input != nil {
		if input.ClientContext == nil {
			input.ClientContext = &ClientContext{Client: "cli", Version: c.version, ExecutionContext: c.executionContext}
		}
		var err error
		body, err = jsonBody(input)
		if err != nil {
			return nil, 0, fmt.Errorf("marshaling request: %w", err)
		}
	}
	endpoint, err := c.jobEndpoint(id)
	if err != nil {
		return nil, 0, err
	}
	req, err := bearerRequest(ctx, method, endpoint, body, c.apiKey, c.version)
	if err != nil {
		return nil, 0, fmt.Errorf("creating %s: %w", label, err)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if guard != "" {
		req.Header.Set(guard, value)
	}
	if mode == adaptiveStatus {
		req.Header.Set("X-TTSBuddy-Polling", "adaptive-v3")
		req.Header.Set("X-TTSBuddy-Polling-Client", "cli")
	} else if mode == phononStatus && id != "" && input == nil {
		req.Header.Set("X-TTSBuddy-Polling", "adaptive-v2")
	}
	metadataOnly := mode == metadataStatus && CandidateAudioEnabled()
	if metadataOnly {
		q := req.URL.Query()
		q.Set("metadata_only", "true")
		req.URL.RawQuery = q.Encode()
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if !probe && CandidateAudioEnabled() {
			return nil, 0, errCandidate
		}
		return nil, 0, fmt.Errorf("sending %s: %w", label, err)
	}
	defer closeBody(resp.Body)
	if guard != "" && resp.StatusCode < 300 && resp.Header.Get(guard) != "supported" {
		return nil, resp.StatusCode, ErrJobIdentity
	}
	if probe {
		return parseResponse(resp)
	}
	result, status, err := taskResponse(resp, id, key, metadataOnly)
	if result != nil && mode == adaptiveStatus && status == http.StatusTooManyRequests {
		// Fail closed even when a proxy supplies invalid or conflicting
		// Retry-After fields. Preserve the same floor for error reporting.
		result.raisePollFloor(5)
		if input != nil {
			result.mergeRetryHeaders(resp.Header)
		}
		var failure *APIResponseError
		if errors.As(err, &failure) {
			failure.Response.RetryAfterSeconds = result.RetryAfterSeconds
		}
	}
	if result != nil && (mode != adaptiveStatus || input == nil) {
		result.PollV3 = false
	}
	return result, status, err
}

const maxAudioSize = 500 << 20

var downloadRetryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}

func NewDownloadClient(apiHost string) *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			return ValidateDownloadURL(req.URL.String(), apiHost)
		},
	}
}

// DownloadAudio validates the source and writes atomically, capped at 500 MB.
func (c *Client) DownloadAudio(ctx context.Context, audioURL, destPath string) error {
	_, err := c.DownloadAudioWithSize(ctx, audioURL, destPath)
	return err
}

// DownloadAudioWithSize downloads an audio file atomically and returns bytes written.
func (c *Client) DownloadAudioWithSize(ctx context.Context, audioURL, destPath string) (int64, error) {
	return c.downloadAudioWithLimit(ctx, audioURL, destPath, maxAudioSize)
}

func (c *Client) downloadAudioWithLimit(ctx context.Context, audioURL, destPath string, maxBytes int64) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	resp, err := OpenDownload(ctx, audioURL, apiHostFromURL(c.apiURL))
	if err != nil {
		return 0, err
	}
	defer closeBody(resp.Body)

	f, err := os.CreateTemp(filepath.Dir(destPath), filepath.Base(destPath)+".part.*")
	if err != nil {
		return 0, fmt.Errorf("creating temp file: %w", err)
	}
	n, err := CopyBounded(f, resp.Body, maxBytes)
	stage := "writing audio data"
	if closeErr := f.Close(); err == nil {
		err, stage = closeErr, "closing temp file"
	}
	if err == nil {
		err, stage = os.Rename(f.Name(), destPath), "finalizing download"
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return 0, fmt.Errorf("%s: %w", stage, err)
	}
	return n, nil
}

// OpenDownload returns a validated response. The caller owns its body.
func OpenDownload(ctx context.Context, raw, host string) (*http.Response, error) {
	if CandidateAudioEnabled() {
		return openCandidateAudio(ctx, raw, &http.Transport{DisableKeepAlives: true, DisableCompression: true})
	}
	if err := ValidateDownloadURL(raw, host); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, fmt.Errorf("creating download request: %w", err)
	}
	client := NewDownloadClient(host)
	for attempt := 0; ; attempt++ {
		resp, err := client.Do(req.Clone(ctx))
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("downloading audio: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		_, _ = io.CopyN(io.Discard, resp.Body, 1024)
		closeBody(resp.Body)
		if attempt >= len(downloadRetryDelays) || !retryableDownloadStatus(resp.StatusCode) {
			return nil, &DownloadStatusError{resp.StatusCode}
		}
		if err := sleepContext(ctx, downloadRetryDelays[attempt]); err != nil {
			return nil, err
		}
	}
}

type DownloadStatusError struct {
	StatusCode int
}

func (e *DownloadStatusError) Error() string {
	return fmt.Sprintf("download failed with status %d", e.StatusCode)
}

// A fresh storage URL or a later retry may resolve these statuses.
func IsRetryableDownloadError(err error) bool {
	var statusErr *DownloadStatusError
	return errors.As(err, &statusErr) && retryableDownloadStatus(statusErr.StatusCode)
}

func retryableDownloadStatus(status int) bool {
	return oneOf(status, 400, 403, 404, 408, 409, 425, 429, 500, 502, 503, 504)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// ValidateDownloadURL checks that a download URL uses an allowed scheme and host.
// Allowed: HTTPS to API host or *.amazonaws.com; HTTP only for localhost.
func ValidateDownloadURL(rawURL, apiHost string) error {
	u, err := url.Parse(rawURL)
	if err != nil || rawURL == "" {
		return fmt.Errorf("invalid download URL: %v", err)
	}
	host := u.Hostname()

	switch u.Scheme {
	case "https":
		if allowedDownloadHost(host, apiHost) {
			return nil
		}
		return fmt.Errorf("download host %q not in allowed list (API host, *.amazonaws.com, or localhost)", host)
	case "http":
		if localDownloadHost(host) {
			return nil
		}
		return fmt.Errorf("refusing to download over insecure HTTP from %s", host)
	default:
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

func localDownloadHost(host string) bool {
	return oneOf(host, "localhost", "127.0.0.1", "::1")
}

func allowedDownloadHost(host, apiHost string) bool {
	return host == apiHost || strings.HasSuffix(host, ".amazonaws.com") || localDownloadHost(host)
}

func apiHostFromURL(apiURL string) string {
	u, err := url.Parse(apiURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// CopyBounded copies up to maxBytes from src to dst. Returns an error if the
// source has more data than maxBytes (hard fail, not truncate).
func CopyBounded(dst io.Writer, src io.Reader, maxBytes int64) (int64, error) {
	n, err := io.Copy(dst, io.LimitReader(src, maxBytes))
	if err == nil {
		if extra, _ := src.Read(make([]byte, 1)); extra > 0 {
			err = fmt.Errorf("download exceeds %dMB size limit", maxBytes/(1<<20))
		}
	}
	return n, err
}

// Public catalogs use a separate client without a bearer credential.
func (c *Client) FetchVoices(ctx context.Context, base string) ([]Voice, error) {
	if strings.TrimRight(base, "/") == config.DefaultTTSAPIBaseURL {
		catalog, err := c.FetchHostedCatalog(ctx, base)
		if err != nil {
			return nil, err
		}
		return catalog.Voices, nil
	}
	raw, err := c.fetchVoiceResponse(ctx, base)
	if err != nil {
		return nil, err
	}
	return parseVoiceResponse(raw)
}

func (c *Client) FetchHostedCatalog(ctx context.Context, base string) (*HostedCatalog, error) {
	raw, err := c.fetchVoiceResponse(ctx, base)
	if err != nil {
		return nil, err
	}
	return parseHostedCatalog(raw, strings.TrimRight(base, "/") == config.DefaultTTSAPIBaseURL)
}

func (c *Client) fetchVoiceResponse(ctx context.Context, base string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client := &http.Client{}
	if CandidateAudioEnabled() {
		if !CandidateAudioReady() || base != os.Getenv(candidateEnv)+"/api/serverless-candidate" {
			return nil, errCandidate
		}
		client.CheckRedirect = stopRedirect
	}
	base = strings.TrimRight(base, "/")
	if base == config.DefaultTTSAPIBaseURL {
		client.CheckRedirect = stopRedirect
	}
	return c.readVoiceResponse(ctx, client, base+"/api/v1/voices")
}

func (c *Client) readVoiceResponse(ctx context.Context, client *http.Client, voiceURL string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, voiceURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating voice request: %w", err)
	}
	req.Header.Set("User-Agent", "ttsbuddy-cli/"+c.version)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching voices: %w", err)
	}
	defer closeBody(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("voice API returned status %d", resp.StatusCode)
	}
	if voiceURL == config.DefaultTTSAPIBaseURL+"/api/v1/voices" {
		if mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			return nil, errRuntimeCatalog
		}
	}
	data, err := readBounded(resp.Body, maxResponseSize)
	if err != nil {
		return nil, fmt.Errorf("reading voice response: %w", err)
	}
	if len(data) > maxResponseSize {
		return nil, fmt.Errorf("voice response too large (>%dMB)", maxResponseSize>>20)
	}
	var raw json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decoding voice response: %w", err)
	}

	return raw, nil
}

// ResolveStatusURL prepends the API base URL to a relative status_url.
func (c *Client) ResolveStatusURL(path string) string {
	if strings.HasPrefix(path, "http") {
		return path
	}
	u, err := url.Parse(c.apiURL)
	if err != nil {
		return c.apiURL + path
	}
	return u.Scheme + "://" + u.Host + path
}

func RetryAfterHeader(resp *http.Response) int {
	if resp != nil {
		seconds, _ := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC())
		return seconds
	}
	return 0
}

const maxResponseSize = 10 << 20

func parseResponse(resp *http.Response) (*TTSResponse, int, error) {
	status := resp.StatusCode
	data, err := readBounded(resp.Body, maxResponseSize)
	if err != nil {
		return nil, status, fmt.Errorf("reading response body: %w", err)
	}

	var r TTSResponse
	// Even malformed error pages must retain HTTP retry policy.
	failure := ""
	if len(data) > maxResponseSize {
		failure = fmt.Sprintf("response too large (>%dMB, HTTP %d)", maxResponseSize>>20, status)
	} else if parseErr := decodeTTSResponse(data, status, &r); parseErr != nil {
		if status < 400 {
			return nil, status, fmt.Errorf("parsing response (status %d): %w", status, parseErr)
		}
		failure = fmt.Sprintf("HTTP %d response was not JSON", status)
	}
	if failure != "" {
		r = TTSResponse{Error: &APIError{Code: statusToErrorCode(status), Message: failure}}
	}
	if n := r.RetryAfterSeconds; n == nil || *n < 0 || int64(*n) > maxParsedRetryAfterSeconds {
		r.RetryAfterSeconds = nil
		if seconds, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC()); ok {
			r.RetryAfterSeconds = &seconds
		}
	}
	if failure != "" || status >= 400 {
		err = &APIResponseError{status, r}
	}
	return &r, status, err
}

const maxParsedRetryAfterSeconds = int64(math.MaxInt64 / time.Second)

// Valid zero (or a past date) is distinct from a missing hint.
func parseRetryAfter(value string, now time.Time) (int, bool) {
	limit := min(maxParsedRetryAfterSeconds, math.MaxInt)
	value = strings.TrimSpace(value)
	// Delay-seconds is unsigned decimal. Parse directly at the platform's int width.
	if value != "" && value[0] >= '0' && value[0] <= '9' {
		n, err := strconv.Atoi(value)
		if err != nil || int64(n) > limit {
			return 0, false
		}
		return n, true
	}
	when, err := http.ParseTime(value)
	seconds := math.Ceil(max(0, when.Sub(now).Seconds()))
	if err != nil || seconds > float64(limit) {
		return 0, false
	}
	return int(seconds), true
}

const ErrForbidden = "FORBIDDEN"

func statusToErrorCode(status int) string {
	switch status {
	case 401:
		return ErrInvalidKey
	case 403:
		return ErrForbidden
	case 404:
		return ErrNotFound
	case 429:
		return ErrRateLimited
	}
	if status >= 500 {
		return ErrInternalError
	}
	return ErrInvalidRequest
}
