package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

const maxCLIAuthBody = 1 << 20

type CLIAuthCredential struct {
	Token     string `json:"token,omitempty"`
	Type      string `json:"type"`
	Scope     string `json:"scope,omitempty"`
	Status    string `json:"status,omitempty"`
	Usable    bool   `json:"usable"`
	ExpiresAt string `json:"expires_at,omitempty"`
}
type CLIEntitlement struct {
	Status    string `json:"status"`
	APIAccess bool   `json:"api_access"`
}
type CLIAuthResponse struct {
	Success     bool               `json:"success"`
	Status      string             `json:"status,omitempty"`
	Replaced    bool               `json:"replaced,omitempty"`
	Credential  *CLIAuthCredential `json:"credential,omitempty"`
	Entitlement *CLIEntitlement    `json:"entitlement,omitempty"`
}

type CLIAuthHTTPError struct {
	StatusCode        int
	RetryAfterSeconds int
}

func (e *CLIAuthHTTPError) Error() string {
	return fmt.Sprintf("CLI authentication request failed with status %d", e.StatusCode)
}

type CLIAuthClient struct {
	httpClient           *http.Client
	url, bearer, version string
}

func NewCLIAuthClient(baseURL, bearerToken, version string, allowCustom bool) (*CLIAuthClient, error) {
	baseURL = strings.TrimSpace(baseURL)
	if err := config.CheckCredentialedAPIURL(baseURL, allowCustom); err != nil {
		return nil, err
	}
	parsed := accessURL(baseURL)
	if parsed == nil {
		return nil, errors.New("invalid CLI auth URL")
	}
	if parsed.Path != "/v1/cli-auth" && (parsed.Path != "/functions/v1/cli-auth" || !isLoopbackHost(parsed.Hostname())) {
		return nil, errors.New("CLI auth URL must end with /v1/cli-auth")
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many CLI auth redirects")
		}
		if !sameOrigin(req.URL, parsed) {
			return errors.New("refusing cross-origin CLI auth redirect")
		}
		return nil
	}}
	return &CLIAuthClient{client, parsed.String(), bearerToken, version}, nil
}

func accessURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil
	}
	return u
}

func isLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func (c *CLIAuthClient) Exchange(ctx context.Context) (*CLIAuthResponse, int, error) {
	return c.do(ctx, http.MethodPost, nil)
}
func (c *CLIAuthClient) ExchangeBrowser(ctx context.Context) (*CLIAuthResponse, int, error) {
	return c.do(ctx, http.MethodPost, strings.NewReader(`{"method":"browser"}`))
}
func (c *CLIAuthClient) Status(ctx context.Context) (*CLIAuthResponse, int, error) {
	return c.do(ctx, http.MethodGet, nil)
}
func (c *CLIAuthClient) Revoke(ctx context.Context) (*CLIAuthResponse, int, error) {
	return c.do(ctx, http.MethodDelete, nil)
}

func (c *CLIAuthClient) do(ctx context.Context, method string, body io.Reader) (*CLIAuthResponse, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := bearerRequest(ctx, method, c.url, body, c.bearer, c.version)
	if err != nil {
		return nil, 0, errors.New("creating CLI authentication request")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, errors.New("sending CLI authentication request")
	}
	defer closeBody(resp.Body)
	status := resp.StatusCode
	if status/100 != 2 {
		after := RetryAfterHeader(resp)
		_, _ = io.CopyN(io.Discard, resp.Body, maxCLIAuthBody+1)
		return nil, status, &CLIAuthHTTPError{status, after}
	}
	data, err := readBounded(resp.Body, maxCLIAuthBody)
	var r CLIAuthResponse
	if err != nil || len(data) > maxCLIAuthBody || json.Unmarshal(data, &r) != nil {
		return nil, status, errors.New("invalid CLI authentication response")
	}
	return &r, status, nil
}
