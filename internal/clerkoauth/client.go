package clerkoauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	callbackPath     = "/callback"
	defaultTimeout   = 5 * time.Minute
	maxTokenResponse = 1 << 20
)

type Config struct {
	IssuerURL         string
	ClientID          string
	AllowCustomIssuer bool
	OpenBrowser       func(string) error
	Output            io.Writer
	HTTPClient        *http.Client
	Timeout           time.Duration
}

type Client struct {
	issuer      *url.URL
	clientID    string
	openBrowser func(string) error
	output      io.Writer
	httpClient  *http.Client
	timeout     time.Duration
}

func New(cfg Config) (*Client, error) {
	id := strings.TrimSpace(cfg.ClientID)
	if id == "" {
		return nil, errors.New("browser authentication is not configured: missing Clerk OAuth client ID")
	}
	u, err := url.Parse(strings.TrimSpace(cfg.IssuerURL))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return nil, errors.New("invalid Clerk OAuth issuer")
	}
	localHTTP := cfg.AllowCustomIssuer && u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !localHTTP {
		return nil, errors.New("clerk OAuth issuer must use HTTPS")
	}
	u.Path = ""
	if cfg.OpenBrowser == nil {
		cfg.OpenBrowser = systemOpenBrowser
	}
	if cfg.Output == nil {
		cfg.Output = io.Discard
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("OAuth redirect refused")
		}}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	return &Client{u, id, cfg.OpenBrowser, cfg.Output, cfg.HTTPClient, cfg.Timeout}, nil
}

type callbackResult struct {
	code   string
	denied bool
}

func (c *Client) Run(ctx context.Context) (string, error) {
	state, err := randomValue()
	var verifier string
	if err == nil {
		verifier, err = randomValue()
	}
	if err != nil {
		return "", errors.New("starting browser authentication")
	}
	challengeHash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeHash[:])

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", errors.New("starting local browser callback")
	}
	defer func() { _ = listener.Close() }()
	redirectURI := "http://" + listener.Addr().String() + callbackPath
	resultCh := make(chan callbackResult, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: callbackHandler(state, resultCh)}
	var serving sync.WaitGroup
	serving.Go(func() { _ = server.Serve(listener) })
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		serving.Wait()
	}()

	authorizeURL := *c.issuer
	authorizeURL.Path = "/oauth/authorize"
	authorizeURL.RawQuery = url.Values{
		"client_id": {c.clientID}, "response_type": {"code"}, "redirect_uri": {redirectURI},
		"scope": {"profile"}, "state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}.Encode()
	if link := authorizeURL.String(); c.openBrowser(link) != nil {
		_, _ = fmt.Fprintf(c.output, "Could not open a browser. Open this URL to continue:\n%s\n", link)
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	select {
	case result := <-resultCh:
		if result.denied {
			return "", errors.New("browser sign-in was denied")
		}
		return c.exchangeCode(ctx, result.code, verifier, redirectURI)
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("browser sign-in timed out")
		}
		return "", errors.New("browser sign-in canceled")
	}
}

func callbackHandler(expectedState string, resultCh chan<- callbackResult) http.Handler {
	var accepted atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != callbackPath {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		result := callbackResult{code: q.Get("code"), denied: q.Get("error") != ""}
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(expectedState)) != 1 ||
			(result.code == "" && !result.denied) {
			http.Error(w, "Invalid sign-in callback.", http.StatusBadRequest)
			return
		}
		if !accepted.Swap(true) {
			select {
			case resultCh <- result:
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = io.WriteString(w, "TTS Buddy CLI sign-in received. You can close this window.\n")
				return
			default:
			}
		}
		http.Error(w, "Sign-in callback already received.", http.StatusConflict)
	})
}

func (c *Client) exchangeCode(ctx context.Context, code, verifier, redirectURI string) (string, error) {
	tokenURL := *c.issuer
	tokenURL.Path = "/oauth/token"
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {c.clientID},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirectURI},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL.String(), strings.NewReader(form.Encode()))
	var resp *http.Response
	if err == nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err = c.httpClient.Do(req)
	}
	if err != nil {
		return "", errors.New("exchanging browser authorization")
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse+1))
	if readErr != nil || len(body) > maxTokenResponse || resp.StatusCode/100 != 2 {
		return "", errors.New("browser authorization exchange failed")
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(body, &token) != nil || token.AccessToken == "" {
		return "", errors.New("browser authorization exchange returned an invalid response")
	}
	return token.AccessToken, nil
}

func randomValue() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func systemOpenBrowser(rawURL string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	}
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, rawURL).Start()
}
