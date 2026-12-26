package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

// Client is the HTTP client for the agent-tts API.
type Client struct {
	httpClient       *http.Client
	apiURL           string
	apiKey           string
	version          string
	executionContext string
}

// NewClient creates a new API client.
func NewClient(apiURL, apiKey, version string) *Client {
	return NewClientWithExecutionContext(apiURL, apiKey, version, "unknown")
}

// NewClientWithExecutionContext creates an API client whose synthesis
// requests carry the CLI's declared execution context.
func NewClientWithExecutionContext(apiURL, apiKey, version, executionContext string) *Client {
	if !strings.ContainsAny(apiURL, "?#") {
		apiURL = strings.TrimRight(apiURL, "/")
	}
	return &Client{
		httpClient:       newAPIHTTPClient(apiURL),
		apiURL:           apiURL,
		apiKey:           apiKey,
		version:          version,
		executionContext: executionContext,
	}
}

func newAPIHTTPClient(apiURL string) *http.Client {
	origin := apiOrigin(apiURL)
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if CandidateAudioEnabled() {
				return http.ErrUseLastResponse
			}
			if len(via) >= 10 {
				return fmt.Errorf("too many API redirects")
			}
			if origin == nil || !sameOrigin(req.URL, origin) {
				return fmt.Errorf("refusing cross-origin API redirect to %s", req.URL.Redacted())
			}
			// A status redirect may change the path, but never the requested job.
			if via[0].Method == http.MethodGet {
				if id := via[0].URL.Query().Get("id"); id != "" {
					q, err := url.ParseQuery(req.URL.RawQuery)
					if err != nil || len(q["id"]) != 1 || q.Get("id") != id {
						return ErrJobIdentity
					}
				}
			}
			return nil
		},
	}
}

func apiOrigin(rawURL string) *url.URL {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}
}

func sameOrigin(candidate, origin *url.URL) bool {
	if candidate == nil || origin == nil {
		return false
	}
	return strings.EqualFold(candidate.Scheme, origin.Scheme) &&
		strings.EqualFold(candidate.Host, origin.Host)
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
	result, status, err := parseResponse(resp)
	if err != nil {
		var badType *json.UnmarshalTypeError
		if errors.As(err, &badType) && badType.Field == "job_id" {
			return nil, status, ErrJobIdentity
		}
		return result, status, err
	}
	if strings.TrimSpace(result.JobID) == "" || strings.HasPrefix(result.JobID, "-") ||
		(requested != "" && result.JobID != requested) {
		return nil, status, ErrJobIdentity
	}
	return result, status, nil
}

// Speak submits a TTS request. Returns the parsed response, HTTP status code, and any error.
func (c *Client) Speak(ctx context.Context, req SpeakRequest, idempotencyKey string) (*TTSResponse, int, error) {
	if CandidateAudioEnabled() && !candidateRequest(c.apiURL, idempotencyKey) {
		return nil, 0, ErrJobEndpoint
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if req.ClientContext == nil {
		req.ClientContext = &ClientContext{
			Client:           "cli",
			Version:          c.version,
			ExecutionContext: c.executionContext,
		}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, 0, fmt.Errorf("marshaling request: %w", err)
	}

	endpoint, err := c.jobEndpoint("")
	if err != nil {
		return nil, 0, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("creating request: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "ttsbuddy-cli/"+c.version)
	if idempotencyKey != "" {
		httpReq.Header.Set("Idempotency-Key", idempotencyKey)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if CandidateAudioEnabled() {
			return nil, 0, errCandidate
		}
		return nil, 0, fmt.Errorf("sending request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	return taskResponse(resp, "", idempotencyKey, false)
}

// GetStatus checks job status. Returns the parsed response and any error.
func (c *Client) GetStatus(ctx context.Context, jobID string) (*TTSResponse, int, error) {
	return c.getStatus(ctx, jobID, false)
}

// GetStatusMetadata reads the committed candidate snapshot without issuing a
// single-use delivery ticket. Legacy endpoints retain their original contract.
func (c *Client) GetStatusMetadata(ctx context.Context, jobID string) (*TTSResponse, int, error) {
	return c.getStatus(ctx, jobID, CandidateAudioEnabled())
}

func (c *Client) getStatus(ctx context.Context, jobID string, metadataOnly bool) (*TTSResponse, int, error) {
	if CandidateAudioEnabled() && !candidateRequest(c.apiURL, jobID) {
		return nil, 0, ErrJobEndpoint
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	if strings.TrimSpace(jobID) == "" {
		return nil, 0, ErrJobIdentity
	}
	reqURL, err := c.jobEndpoint(jobID)
	if err != nil {
		return nil, 0, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("creating request: %w", err)
	}

	if metadataOnly {
		query := httpReq.URL.Query()
		query.Set("metadata_only", "true")
		httpReq.URL.RawQuery = query.Encode()
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("User-Agent", "ttsbuddy-cli/"+c.version)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if CandidateAudioEnabled() {
			return nil, 0, errCandidate
		}
		return nil, 0, fmt.Errorf("sending request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	return taskResponse(resp, jobID, "", metadataOnly)
}

// VerifyCredential performs the authenticated, read-only agent endpoint probe
// used by doctor. The endpoint authenticates and checks entitlement before it
// validates the required job ID, so an authenticated request without an ID
// returns the stable INVALID_REQUEST response without creating work.
func (c *Client) VerifyCredential(ctx context.Context) (*TTSResponse, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	endpoint, err := c.jobEndpoint("")
	if err != nil {
		return nil, 0, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("creating credential verification request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("User-Agent", "ttsbuddy-cli/"+c.version)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, 0, fmt.Errorf("sending credential verification request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	return parseResponse(resp)
}

// maxAudioSize caps audio downloads to prevent disk/memory exhaustion.
const maxAudioSize = 500 * 1024 * 1024 // 500MB

var downloadRetryDelays = []time.Duration{
	500 * time.Millisecond,
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
}

// NewDownloadClient creates an HTTP client with redirect validation.
// Each redirect hop is validated against the same scheme + host policy.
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

// DownloadAudio downloads an audio file atomically.
// Validates URL scheme + host, uses unique temp file, caps size at 500MB.
func (c *Client) DownloadAudio(ctx context.Context, audioURL, destPath string) error {
	_, err := c.DownloadAudioWithSize(ctx, audioURL, destPath)
	return err
}

// DownloadAudioWithSize downloads an audio file atomically and returns bytes written.
func (c *Client) DownloadAudioWithSize(ctx context.Context, audioURL, destPath string) (int64, error) {
	return c.downloadAudioWithLimit(ctx, audioURL, destPath, maxAudioSize)
}

func (c *Client) downloadAudioWithLimit(ctx context.Context, audioURL, destPath string, maxBytes int64) (int64, error) {
	apiHost := apiHostFromURL(c.apiURL)

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	resp, err := OpenDownload(ctx, audioURL, apiHost)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()

	dir := filepath.Dir(destPath)
	f, err := os.CreateTemp(dir, filepath.Base(destPath)+".part.*")
	if err != nil {
		return 0, fmt.Errorf("creating temp file: %w", err)
	}
	tmp := f.Name()

	written, copyErr := CopyBounded(f, resp.Body, maxBytes)
	closeErr := f.Close()

	if copyErr != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("writing audio data: %w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("closing temp file: %w", closeErr)
	}

	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("finalizing download: %w", err)
	}

	return written, nil
}

// OpenDownload opens a validated audio download response, retrying short-lived
// storage readiness failures before returning the first successful 200 response.
// The caller must close the returned response body.
func OpenDownload(ctx context.Context, audioURL, apiHost string) (*http.Response, error) {
	if CandidateAudioEnabled() {
		return openCandidateAudio(ctx, audioURL, &http.Transport{DisableKeepAlives: true, DisableCompression: true})
	}
	if err := ValidateDownloadURL(audioURL, apiHost); err != nil {
		return nil, err
	}

	dlClient := NewDownloadClient(apiHost)
	var lastStatus int

	attempts := 1 + len(downloadRetryDelays)
	for attempt := 0; attempt < attempts; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, audioURL, nil)
		if err != nil {
			return nil, fmt.Errorf("creating download request: %w", err)
		}

		resp, err := dlClient.Do(httpReq)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("downloading audio: %w", err)
		}

		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}

		lastStatus = resp.StatusCode
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()

		if !retryableDownloadStatus(lastStatus) || attempt == attempts-1 {
			break
		}

		if err := sleepContext(ctx, downloadRetryDelays[attempt]); err != nil {
			return nil, err
		}
	}

	return nil, &DownloadStatusError{StatusCode: lastStatus}
}

// DownloadStatusError is returned when storage answers the download request
// but does not return a successful response.
type DownloadStatusError struct {
	StatusCode int
}

func (e *DownloadStatusError) Error() string {
	return fmt.Sprintf("download failed with status %d", e.StatusCode)
}

// IsRetryableDownloadError reports whether a download failure may be resolved
// by refreshing stale storage state or retrying later.
func IsRetryableDownloadError(err error) bool {
	var statusErr *DownloadStatusError
	return errors.As(err, &statusErr) && retryableDownloadStatus(statusErr.StatusCode)
}

func retryableDownloadStatus(status int) bool {
	switch status {
	case http.StatusBadRequest,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusRequestTimeout,
		http.StatusConflict,
		http.StatusTooEarly,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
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
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil
		}
		return fmt.Errorf("refusing to download over insecure HTTP from %s", host)
	default:
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

// allowedDownloadHost checks if the host is trusted for audio downloads.
func allowedDownloadHost(host, apiHost string) bool {
	if host == apiHost {
		return true
	}
	if strings.HasSuffix(host, ".amazonaws.com") {
		return true
	}
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	return false
}

// apiHostFromURL extracts the hostname from a URL string.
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
	written, err := io.Copy(dst, io.LimitReader(src, maxBytes))
	if err != nil {
		return written, err
	}
	// Probe for more data beyond the limit
	probe := make([]byte, 1)
	if n, _ := src.Read(probe); n > 0 {
		return written, fmt.Errorf("download exceeds %dMB size limit", maxBytes/1024/1024)
	}
	return written, nil
}

// FetchVoices retrieves the voice catalog from the upstream TTS API.
// This is a public endpoint — no API key required.
func (c *Client) FetchVoices(ctx context.Context, ttsAPIBaseURL string) ([]Voice, error) {
	raw, err := c.fetchVoiceResponse(ctx, ttsAPIBaseURL)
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
	return ParseHostedCatalog(raw)
}

const compatibleCatalogURL = "https://www.ttsbuddy.com/api/v2/voices"

var errCatalogRouteMissing = errors.New("compatible voice catalog route is unavailable")

func (c *Client) fetchVoiceResponse(ctx context.Context, ttsAPIBaseURL string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client := &http.Client{}
	if CandidateAudioEnabled() {
		if !CandidateAudioReady() || ttsAPIBaseURL != os.Getenv(candidateEnv)+"/api/serverless-candidate" {
			return nil, errCandidate
		}
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	base := strings.TrimRight(ttsAPIBaseURL, "/")
	// Only opt production into the additive catalog. Keep a custom or private
	// candidate host isolated. Fall back only for a missing v2 route, never
	// for a failed readiness check or an inconsistent live catalog.
	if !CandidateAudioEnabled() && base == config.DefaultTTSAPIBaseURL {
		data, err := c.readVoiceResponse(ctx, client, compatibleCatalogURL)
		if !errors.Is(err, errCatalogRouteMissing) {
			return data, err
		}
	}
	return c.readVoiceResponse(ctx, client, base+"/api/v1/voices")
}

func (c *Client) readVoiceResponse(ctx context.Context, client *http.Client, voiceURL string) (json.RawMessage, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, voiceURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating voice request: %w", err)
	}
	httpReq.Header.Set("User-Agent", "ttsbuddy-cli/"+c.version)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("fetching voices: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if voiceURL == compatibleCatalogURL && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed ||
		(resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html"))) {
		return nil, errCatalogRouteMissing
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("voice API returned status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("reading voice response: %w", err)
	}
	if len(data) > maxResponseSize {
		return nil, fmt.Errorf("voice response too large (>%dMB)", maxResponseSize/1024/1024)
	}
	var raw json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decoding voice response: %w", err)
	}

	return raw, nil
}

// ResolveStatusURL prepends the API base URL to a relative status_url.
func (c *Client) ResolveStatusURL(statusURL string) string {
	if strings.HasPrefix(statusURL, "http") {
		return statusURL
	}
	parsed, err := url.Parse(c.apiURL)
	if err != nil {
		return c.apiURL + statusURL
	}
	return fmt.Sprintf("%s://%s%s", parsed.Scheme, parsed.Host, statusURL)
}

// RetryAfterHeader extracts the Retry-After header value in seconds. It
// accepts both delta-seconds and HTTP-date forms. Invalid or negative values
// return 0. A zero value is also returned for an already elapsed date.
func RetryAfterHeader(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	seconds, _ := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC())
	return seconds
}

// maxResponseSize caps API response reads to prevent memory exhaustion.
const maxResponseSize = 10 * 1024 * 1024 // 10MB

func parseResponse(resp *http.Response) (*TTSResponse, int, error) {
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("reading response body: %w", err)
	}
	if len(data) > maxResponseSize {
		// Wrap as APIResponseError so retry logic treats it correctly based on
		// HTTP status (e.g., oversized 401 fails immediately, not retried).
		synthetic := TTSResponse{
			Success: false,
			Error: &APIError{
				Code:    statusToErrorCode(resp.StatusCode),
				Message: fmt.Sprintf("response too large (>%dMB, HTTP %d)", maxResponseSize/1024/1024, resp.StatusCode),
			},
		}
		if retry, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC()); ok {
			synthetic.RetryAfterSeconds = &retry
		}
		return &synthetic, resp.StatusCode, &APIResponseError{
			StatusCode: resp.StatusCode,
			Response:   synthetic,
		}
	}

	var ttsResp TTSResponse
	if err := json.Unmarshal(data, &ttsResp); err != nil {
		// Non-JSON response (e.g., reverse proxy HTML error page).
		// For error status codes, synthesize an APIResponseError so retry
		// and user-guidance logic still works based on HTTP status.
		if resp.StatusCode >= 400 {
			synthetic := TTSResponse{
				Success: false,
				Error: &APIError{
					Code:    statusToErrorCode(resp.StatusCode),
					Message: fmt.Sprintf("HTTP %d response was not JSON", resp.StatusCode),
				},
			}
			if retry, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC()); ok {
				synthetic.RetryAfterSeconds = &retry
			}
			return &synthetic, resp.StatusCode, &APIResponseError{
				StatusCode: resp.StatusCode,
				Response:   synthetic,
			}
		}
		return nil, resp.StatusCode, fmt.Errorf("parsing response (status %d): %w", resp.StatusCode, err)
	}
	if ttsResp.RetryAfterSeconds != nil {
		value := *ttsResp.RetryAfterSeconds
		if value < 0 || int64(value) > maxParsedRetryAfterSeconds {
			ttsResp.RetryAfterSeconds = nil
		}
	}

	// A valid body value is authoritative. Only fill from the header when the
	// API omitted JSON timing entirely (including 202 processing responses).
	if ttsResp.RetryAfterSeconds == nil {
		if retry, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC()); ok {
			ttsResp.RetryAfterSeconds = &retry
		}
	}

	if resp.StatusCode >= 400 {
		return &ttsResp, resp.StatusCode, &APIResponseError{
			StatusCode: resp.StatusCode,
			Response:   ttsResp,
		}
	}

	return &ttsResp, resp.StatusCode, nil
}

// Keep values representable as time.Duration seconds (roughly 292 years),
// while allowing long server hints to be surfaced instead of silently falling
// back to a one-second retry. WithRetry separately bounds automatic waiting.
const maxParsedRetryAfterSeconds = int64(9223372036)

// parseRetryAfter parses the standards-defined Retry-After forms. The bool
// distinguishes a valid zero from an absent/malformed value. Values are
// bounded only by time.Duration's representable seconds; WithRetry separately
// enforces its policy max delay.
func parseRetryAfter(value string, now time.Time) (int, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	digitsOnly := true
	for _, r := range value {
		if r < '0' || r > '9' {
			digitsOnly = false
			break
		}
	}
	if digitsOnly {
		// Atoi intentionally parses into the platform-sized int that the
		// caller returns, rejecting values that cannot fit on this build.
		seconds, err := strconv.Atoi(value)
		if err != nil {
			return 0, false
		}
		if seconds < 0 || int64(seconds) > maxParsedRetryAfterSeconds {
			return 0, false
		}
		return seconds, true
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	if when.Before(now) {
		return 0, true
	}
	secondsFloat := math.Ceil(when.Sub(now).Seconds())
	// Validate both the duration-safe and platform-int bounds before the
	// conversion below. This is important for cross-compiled 32-bit builds.
	if secondsFloat < 0 || secondsFloat > float64(maxParsedRetryAfterSeconds) || secondsFloat > float64(math.MaxInt) {
		return 0, false
	}
	return int(secondsFloat), true
}

// ErrForbidden is used for synthetic (non-JSON) 403 responses where the
// server didn't provide a specific error code. The real API distinguishes
// INACTIVE_SUBSCRIPTION, NO_API_ACCESS, and USAGE_LIMIT_EXCEEDED in JSON.
const ErrForbidden = "FORBIDDEN"

func statusToErrorCode(status int) string {
	switch {
	case status == 401:
		return ErrInvalidKey
	case status == 403:
		return ErrForbidden
	case status == 404:
		return ErrNotFound
	case status == 429:
		return ErrRateLimited
	case status >= 500:
		return ErrInternalError
	default:
		return ErrInvalidRequest
	}
}
