package clerkfapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	clerkAPIVersion      = APIVersion
	maxResponseBodyBytes = 1 << 20
	clientCookieName     = "__client"
	requestTimeout       = 20 * time.Second
)

var errMissingNativeClientToken = errors.New("clerk native client token missing from response")

type Client struct {
	httpClient        *http.Client
	frontendAPIURL    string
	cliVersion        string
	nativeClientToken string
	createdSessionID  string
	origin            *url.URL
	requestIDs        []string
}

func New(frontendAPIURL, cliVersion string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(frontendAPIURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("invalid Clerk Frontend API URL")
	}
	origin := &url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host)}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many Clerk redirects")
		}
		if !sameOrigin(req.URL, origin) {
			return errors.New("refusing cross-origin Clerk redirect")
		}
		markNative(req.URL)
		return nil
	}}
	return &Client{httpClient: client, frontendAPIURL: origin.String(), cliVersion: cliVersion, origin: origin}, nil
}

func markNative(u *url.URL) {
	q := u.Query()
	q.Set("_is_native", "true")
	u.RawQuery = q.Encode()
}

const (
	startFailure = "unable to start Clerk email sign-in"
	wrongSignIn  = "clerk sign-in response did not match challenge"
	wrongSignUp  = "clerk sign-up response did not match challenge"
	signIns      = "/v1/client/sign_ins"
	signUps      = "/v1/client/sign_ups"
	sessions     = "/v1/client/sessions/"
)

// Interactive tasks take priority over retrying an ordinary incorrect code.
func (in *signInResponse) interactive(stage, message string) error {
	if in.CurrentTask == nil && len(in.Tasks) == 0 {
		if !isBrowserRequiredSignInState(in.Status) {
			return nil
		}
		if stage == "validate_sign_in" {
			message = "sign-in requires interactive state: " + string(in.Status)
		}
	}
	return wrapFlowError(stage, browserRequiredWithMessage(message))
}

// Send a challenge or an answer in the form body. Codes must stay out of URLs.
func (c *Client) factor(ctx context.Context, base, id, action string, form url.Values) (*clerkEnvelope, error) {
	form.Set("strategy", "email_code")
	return c.post(ctx, base+"/"+url.PathEscape(id)+"/"+action, form)
}

func (c *Client) StartEmailCode(ctx context.Context, email string) (*Challenge, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := c.begin(ctx, email, startFailure); err != nil {
		return nil, err
	}
	in, err := payload[signInResponse](c.post(ctx, signIns, url.Values{"identifier": {email}}))
	if err == nil {
		err = in.interactive("validate_sign_in", startFailure)
	}
	if err != nil {
		return nil, err
	}
	id, address := in.ID, ""
	for _, f := range in.SupportedFirstFactors {
		if f.Strategy == "email_code" && f.EmailAddressID != "" {
			address = f.EmailAddressID
			break
		}
	}
	if in.Status != SignInNeedsFirstFactor || id == "" || address == "" {
		return nil, errors.New(startFailure)
	}
	form := url.Values{"email_address_id": {address}}
	prepared, err := payload[signInResponse](c.factor(ctx, signIns, id, "prepare_first_factor", form))
	if err != nil {
		return nil, err
	}
	if prepared.ID != "" && prepared.ID != id {
		return nil, errors.New(wrongSignIn)
	}
	if err := prepared.interactive("prepare_first_factor", startFailure); err != nil {
		return nil, err
	}
	if prepared.Status != "" && prepared.Status != SignInNeedsFirstFactor {
		return nil, errors.New(startFailure)
	}
	return &Challenge{id, address}, nil
}

func (c *Client) VerifyEmailCode(ctx context.Context, challenge Challenge, code string) (*SessionProof, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	id := challenge.SignInID
	if strings.TrimSpace(id) == "" || strings.TrimSpace(code) == "" {
		return nil, errors.New("invalid Clerk email sign-in challenge")
	}
	env, err := c.factor(ctx, signIns, id, "attempt_first_factor", url.Values{"code": {code}})
	in, err := payload[signInResponse](env, err)
	if err == nil && in.Status == SignInNeedsFirstFactor {
		switch {
		case hasClerkError(env.Errors, "expired"):
			err = errEmailCodeExpired
		case hasClerkError(env.Errors, "incorrect", "invalid"):
			err = errEmailCodeIncorrect
		}
	}
	if err != nil {
		return nil, wrapFlowError("attempt_first_factor", err)
	}
	if err := in.interactive("validate_sign_in", "pending sign-in task blocks CLI login"); err != nil {
		return nil, err
	}
	switch {
	case in.Status == SignInNeedsFirstFactor:
		err = errEmailCodeIncorrect
	case in.Status != SignInComplete:
		err = fmt.Errorf("unexpected sign-in state: %s", in.Status)
	case in.ID != "" && in.ID != id:
		err = errors.New(wrongSignIn)
	case in.CreatedSessionID == "":
		err = errors.New("clerk sign-in response missing created_session_id")
	default:
		c.createdSessionID = in.CreatedSessionID
		return c.sessionProof(ctx, c.createdSessionID)
	}
	return nil, wrapFlowError("validate_sign_in", err)
}

func signupError(stage string, err error) error {
	switch {
	case stage != "prepare_sign_up_verification" && isSignupEmailExists(err):
		err = errSignupEmailExists
	case isSignupBrowserFallback(err):
		err = errSignupBrowserFallback
	case stage == "create_sign_up":
		return err
	case stage == "attempt_sign_up_verification" && codeContains(err, "expired"):
		err = errEmailCodeExpired
	case stage == "attempt_sign_up_verification" && codeContains(err, "incorrect", "invalid"):
		err = errEmailCodeIncorrect
	}
	return wrapFlowError(stage, err)
}

func (c *Client) StartEmailSignUp(ctx context.Context, email string) (*SignUpChallenge, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := c.begin(ctx, email, "unable to start Clerk email signup"); err != nil {
		return nil, err
	}
	up, err := payload[signUpResponse](c.post(ctx, signUps, url.Values{"email_address": {email}}))
	if err != nil {
		return nil, signupError("create_sign_up", err)
	}
	if err := validateSignUpForEmailCode(up, false); err != nil {
		return nil, wrapFlowError("validate_sign_up", err)
	}
	id := up.ID
	up, err = payload[signUpResponse](c.factor(ctx, signUps, id, "prepare_verification", url.Values{}))
	if err == nil {
		err = up.validate(id, false)
	}
	if err != nil {
		return nil, signupError("prepare_sign_up_verification", err)
	}
	return &SignUpChallenge{id}, nil
}

func (c *Client) VerifyEmailSignUp(ctx context.Context, challenge SignUpChallenge, code string) (*SessionProof, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	id := challenge.SignUpID
	if strings.TrimSpace(id) == "" || strings.TrimSpace(code) == "" {
		return nil, errors.New("invalid Clerk email signup challenge")
	}
	up, err := payload[signUpResponse](c.factor(ctx, signUps, id, "attempt_verification", url.Values{"code": {code}}))
	if err != nil {
		return nil, signupError("attempt_sign_up_verification", err)
	}
	// Cleanup must end a session even if verification fails an identity check.
	if up.CreatedSessionID != "" {
		c.createdSessionID = up.CreatedSessionID
	}
	if err := up.validate(id, true); err != nil {
		return nil, wrapFlowError("validate_sign_up", err)
	}
	proof, err := c.sessionProof(ctx, up.CreatedSessionID)
	if isPendingSessionTask(err) || IsBrowserAuthRequired(err) {
		err = wrapFlowError("validate_session", errSignupBrowserFallback)
	}
	return proof, err
}

func (c *Client) sessionProof(ctx context.Context, sessionID string) (*SessionProof, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, wrapFlowError("validate_session", errors.New("clerk session id is required"))
	}

	path := sessions + url.PathEscape(sessionID)
	session, err := payload[sessionResponse](c.doRequest(ctx, http.MethodGet, path, nil, false))
	switch {
	case err != nil:
		return nil, wrapFlowError("get_session", err)
	case session.CurrentTask != nil || len(session.Tasks) > 0:
		err = browserRequiredWithMessage(errPendingSessionTask.Error())
	case !strings.EqualFold(session.Status, "active"):
		err = errors.New("inactive session cannot be exchanged")
	case session.ID != sessionID:
		err = errors.New("clerk session response did not match created session")
	}
	if err != nil {
		return nil, wrapFlowError("validate_session", err)
	}
	env, err := c.post(ctx, path+"/tokens", nil)
	var jwt string
	if err == nil {
		jwt, err = decodeToken(env)
	}
	if err == nil && jwt == "" {
		err = errors.New("clerk session token response missing jwt")
	}
	if err != nil {
		return nil, wrapFlowError("create_session_token", err)
	}
	c.createdSessionID = sessionID
	return &SessionProof{jwt, sessionID}, nil
}

func (c *Client) Cleanup(ctx context.Context) error {
	sessionID := c.createdSessionID
	defer c.Close()

	if c.nativeClientToken == "" {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	method, path := http.MethodDelete, "/v1/client"
	if sessionID != "" {
		method, path = http.MethodPost, sessions+url.PathEscape(sessionID)+"/end"
	}
	_, err := c.doRequest(ctx, method, path, nil, false)
	return err
}

func (c *Client) Close() {
	c.nativeClientToken, c.createdSessionID, c.requestIDs = "", "", nil
}

func (c *Client) RequestIDs() []string {
	return append([]string{}, c.requestIDs...)
}

// Store only in protected state. Never print this token.
func (c *Client) ExportNativeClientToken() (string, error) {
	if c == nil || strings.TrimSpace(c.nativeClientToken) == "" {
		return "", errors.New("clerk native client token missing")
	}
	return c.nativeClientToken, nil
}

func (c *Client) RestoreNativeClientToken(token string) error {
	if c == nil || strings.TrimSpace(token) == "" || len(token) > 2048 ||
		strings.IndexFunc(token, func(r rune) bool { return r <= ' ' }) >= 0 {
		return errors.New("invalid Clerk native client token")
	}
	c.nativeClientToken = token
	return nil
}

func (c *Client) begin(ctx context.Context, email, invalid string) error {
	if strings.TrimSpace(email) == "" {
		return errors.New(invalid)
	}
	_, err := c.doRequest(ctx, http.MethodPost, "/v1/client", nil, true)
	return err
}

func payload[T any](env *clerkEnvelope, err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	return decodeResponse[T](env)
}

func (c *Client) post(ctx context.Context, path string, form url.Values) (*clerkEnvelope, error) {
	return c.doRequest(ctx, http.MethodPost, path, strings.NewReader(form.Encode()), false)
}

func (up *signUpResponse) validate(id string, complete bool) error {
	if up.ID != id && (complete || up.ID != "") {
		return errors.New(wrongSignUp)
	}
	return validateSignUpForEmailCode(up, complete)
}

func validateSignUpForEmailCode(up *signUpResponse, complete bool) error {
	if up == nil || up.ID == "" {
		return errors.New("clerk sign-up response missing id")
	}
	if len(up.MissingFields) > 0 {
		return errSignupBrowserFallback
	}
	if complete {
		if up.Status != SignUpComplete || len(up.UnverifiedFields) > 0 {
			return errSignupBrowserFallback
		}
		if up.CreatedSessionID == "" {
			return errors.New("clerk sign-up response missing created_session_id")
		}
		return nil
	}
	v := up.Verifications.EmailAddress
	if up.Status != SignUpMissingRequirements || !slices.Equal(up.UnverifiedFields, []string{"email_address"}) ||
		(v != nil && !containsString(v.SupportedStrategies, "email_code")) {
		return errSignupBrowserFallback
	}
	return nil
}

func containsString(values []string, want string) bool { return slices.Contains(values, want) }

func codeContains(err error, fragments ...string) bool {
	req, ok := errors.AsType[*RequestError](err)
	if !ok {
		return false
	}
	code := strings.ToLower(req.Code)
	return slices.ContainsFunc(fragments, func(f string) bool { return strings.Contains(code, f) })
}

func isSignupEmailExists(err error) bool {
	return codeContains(err, "identifier_exists", "email_address_exists", "email_exists")
}

func isSignupBrowserFallback(err error) bool {
	return codeContains(err, "captcha", "legal", "mfa", "multi_factor", "second_factor", "client_trust", "new_password")
}

func isBrowserRequiredSignInState(state SignInState) bool {
	return state == SignInNeedsSecondFactor || state == SignInNeedsClientTrust || state == SignInNeedsNewPassword
}

func (c *Client) doRequest(ctx context.Context, method, path string, body io.Reader,
	expectToken bool) (*clerkEnvelope, error) {
	endpoint, err := c.nativeEndpoint(path)
	var req *http.Request
	if err == nil {
		req, err = http.NewRequestWithContext(ctx, method, endpoint, body)
	}
	if err != nil {
		return nil, errors.New("unable to create Clerk request")
	}
	req.Header.Set("Clerk-API-Version", clerkAPIVersion)
	req.Header.Set("User-Agent", "ttsbuddy-cli/"+c.cliVersion)

	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if c.nativeClientToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.nativeClientToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if urlErr, ok := errors.AsType[*url.Error](err); ok && urlErr.Err != nil {
			return nil, urlErr.Err
		}
		return nil, errors.New("clerk request failed")
	}
	defer func() { _ = resp.Body.Close() }()

	tokenSeen := c.captureNativeClientToken(resp)
	env, parseErr := parseEnvelope(resp)
	if env != nil && env.RequestID != "" {
		c.requestIDs = append(c.requestIDs, env.RequestID)
	}
	if resp.StatusCode >= 400 {
		return nil, buildRequestError(resp, env)
	}
	if parseErr == nil && expectToken && !tokenSeen {
		return nil, errMissingNativeClientToken
	}
	return env, parseErr
}

func (c *Client) nativeEndpoint(path string) (string, error) {
	parsed, err := url.Parse(c.frontendAPIURL + path)
	if err != nil {
		return "", err
	}
	markNative(parsed)
	return parsed.String(), nil
}

func (c *Client) captureNativeClientToken(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	if token := nativeAuthorizationToken(resp.Header.Get("Authorization")); token != "" {
		c.nativeClientToken = token
		return true
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name == clientCookieName && cookie.Value != "" {
			c.nativeClientToken = cookie.Value
			return true
		}
	}
	return false
}

// Native responses may contain a raw token or a Bearer header.
func nativeAuthorizationToken(value string) string {
	value = strings.TrimSpace(value)
	if strings.ContainsAny(value, " \t\r\n") {
		return bearerToken(value)
	}
	return value
}

func parseEnvelope(resp *http.Response) (*clerkEnvelope, error) {
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	switch {
	case err != nil:
		return nil, errors.New("unable to read Clerk response")
	case len(data) > maxResponseBodyBytes:
		return nil, errors.New("clerk response too large")
	case len(bytes.TrimSpace(data)) == 0:
		return &clerkEnvelope{}, nil
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("unable to decode Clerk response")
	}

	env := &clerkEnvelope{Response: raw["response"]}
	_ = json.Unmarshal(raw["request_id"], &env.RequestID)
	_ = json.Unmarshal(raw["jwt"], &env.JWT)
	_ = json.Unmarshal(raw["errors"], &env.Errors)
	return env, nil
}

func decodeResponse[T any](env *clerkEnvelope) (*T, error) {
	if env == nil || len(env.Response) == 0 {
		return nil, errors.New("clerk response missing payload")
	}
	var out T
	if err := json.Unmarshal(env.Response, &out); err != nil {
		return nil, errors.New("unable to decode Clerk payload")
	}
	return &out, nil
}

func decodeToken(env *clerkEnvelope) (string, error) {
	if env != nil && env.JWT != "" {
		return env.JWT, nil
	}
	value, err := decodeResponse[sessionTokenResponse](env)
	if err != nil {
		return "", err
	}
	return value.JWT, nil
}

func buildRequestError(resp *http.Response, env *clerkEnvelope) error {
	reqErr := &RequestError{
		StatusCode:        resp.StatusCode,
		RetryAfterSeconds: retryAfterSeconds(resp.Header.Get("Retry-After")),
	}
	if env != nil {
		reqErr.RequestID = env.RequestID
		if len(env.Errors) > 0 {
			reqErr.Code = env.Errors[0].Code
		}
	}
	return reqErr
}

func retryAfterSeconds(value string) int {
	seconds, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0
	}
	return max(0, seconds)
}

func hasClerkError(errs []clerkErrorResponse, fragments ...string) bool {
	for _, item := range errs {
		candidate := strings.ToLower(item.Code + " " + item.Message + " " + item.LongMessage)
		for _, fragment := range fragments {
			if strings.Contains(candidate, strings.ToLower(fragment)) {
				return true
			}
		}
	}
	return false
}

func bearerToken(value string) string {
	scheme, token, _ := strings.Cut(value, " ")
	if strings.EqualFold(scheme, "Bearer") {
		return strings.TrimSpace(token)
	}
	return ""
}

func sameOrigin(candidate, origin *url.URL) bool {
	return candidate != nil && origin != nil && strings.EqualFold(candidate.Scheme, origin.Scheme) &&
		strings.EqualFold(candidate.Host, origin.Host)
}
