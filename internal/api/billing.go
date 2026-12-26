package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// BillingPlan is the public, provider-safe plan catalogue item.
type BillingPlan struct {
	Name                string `json:"name"`
	DisplayName         string `json:"display_name,omitempty"`
	MonthlyTTSMinutes   *int   `json:"monthly_tts_minutes,omitempty"`
	Currency            string `json:"currency"`
	RecurringUnitAmount int    `json:"recurring_unit_amount"`
	Interval            string `json:"interval"`
	TaxBehavior         string `json:"tax_behavior"`
}

type BillingAction struct {
	Type string   `json:"type"`
	URL  string   `json:"url,omitempty"`
	Argv []string `json:"argv,omitempty"`
}

type BillingSource struct {
	Tier   string `json:"tier"`
	Status string `json:"status"`
}

type BillingUsage struct {
	Month                     string   `json:"month"`
	TTSMinutesUsed            float64  `json:"tts_minutes_used"`
	MonthlyTTSMinutes         *float64 `json:"monthly_tts_minutes"`
	ProjectedRemainingMinutes *float64 `json:"projected_remaining_minutes"`
	UnlimitedMinutes          bool     `json:"unlimited_minutes"`
}

type BillingAuthorization struct {
	State          string `json:"state"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	OwnerActionURL string `json:"owner_action_url,omitempty"`
}

type BillingQuote struct {
	ExpiresAt              string   `json:"expires_at"`
	Currency               string   `json:"currency"`
	ImmediateSubtotalMinor int      `json:"immediate_subtotal_minor"`
	ImmediateTaxMinor      *int     `json:"immediate_tax_minor"`
	ImmediateTotalMinor    *int     `json:"immediate_total_minor"`
	AmountIsEstimate       bool     `json:"amount_is_estimate"`
	RecurringBaseMinor     int      `json:"recurring_base_minor"`
	Interval               string   `json:"interval"`
	TaxBehavior            string   `json:"tax_behavior"`
	ProjectedRemaining     *float64 `json:"projected_remaining_minutes"`
	UnlimitedMinutes       bool     `json:"unlimited_minutes"`
}

type BillingOperationView struct {
	OperationID      string         `json:"operation_id"`
	State            string         `json:"state"`
	TargetPlan       string         `json:"target_plan"`
	EntitlementReady bool           `json:"entitlement_ready"`
	Quote            *BillingQuote  `json:"quote,omitempty"`
	Action           *BillingAction `json:"action,omitempty"`
	Reason           string         `json:"reason,omitempty"`
}

type BillingPlansResponse struct {
	Plans []BillingPlan `json:"plans"`
}
type BillingStatusResponse struct {
	RegistrationID string                 `json:"registration_id"`
	Source         BillingSource          `json:"source"`
	Usage          BillingUsage           `json:"usage"`
	Authorization  BillingAuthorization   `json:"authorization"`
	Operations     []BillingOperationView `json:"operations"`
}

// BillingHTTPError is deliberately separate from TTS API errors so billing
// mutation is never routed through synthesis retry/idempotency code.
type BillingHTTPError struct {
	StatusCode int
	Reason     string
	Action     *BillingAction
}

func (e *BillingHTTPError) Error() string {
	msg := fmt.Sprintf("billing API error %d", e.StatusCode)
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	return msg
}

func (c *Client) billingBaseURL() (string, error) {
	u := accessURL(c.apiURL)
	invalid := &BillingValidationError{"INVALID_CONFIGURATION"}
	if u == nil {
		return "", invalid
	}
	const resource = "/v1/agent-billing"
	u.Path = strings.TrimRight(u.Path, "/")
	if prefix, ok := strings.CutSuffix(u.Path, "/v1/agent-tts"); ok {
		u.Path = prefix + resource
	} else if !strings.HasSuffix(u.Path, resource) {
		return "", invalid
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func invalidBillingResponse() error { return &BillingValidationError{"INVALID_BILLING_RESPONSE"} }

func (c *Client) doBilling(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	base, err := c.billingBaseURL()
	if err != nil {
		return nil, 0, err
	}
	reader, err := jsonBody(body)
	if err != nil {
		return nil, 0, &BillingValidationError{"INVALID_BILLING_REQUEST"}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := bearerRequest(ctx, method, base+path, reader, c.apiKey, c.version)
	if err != nil {
		return nil, 0, &BillingValidationError{"INVALID_CONFIGURATION"}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, &BillingTransportError{}
	}
	defer closeBody(resp.Body)
	status := resp.StatusCode
	data, err := readBounded(resp.Body, maxResponseSize)
	switch {
	case err != nil:
		return nil, status, &BillingTransportError{}
	case len(data) > maxResponseSize:
		return nil, status, invalidBillingResponse()
	case status/100 == 2:
		return data, status, nil
	}
	var payload struct {
		Reason string
		Action *BillingAction
	}
	if json.Unmarshal(data, &payload) != nil {
		return nil, status, invalidBillingResponse()
	}
	action := SanitizeBillingAction(payload.Action, c.apiURL, payload.Reason)
	return nil, status, &BillingHTTPError{status, BillingReason(payload.Reason), action}
}

func decodeBilling[T any](data []byte, target *T, baseURL string) error {
	if json.Unmarshal(data, target) != nil {
		return invalidBillingResponse()
	}
	return validateBillingResponse(target, baseURL)
}

func requestBilling[T any](ctx context.Context, c *Client, path string, body any) (*T, int, error) {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	data, status, err := c.doBilling(ctx, method, path, body)
	if err != nil {
		return nil, status, err
	}
	out := new(T)
	return out, status, decodeBilling(data, out, c.apiURL)
}

func (c *Client) BillingPlans(ctx context.Context) (*BillingPlansResponse, int, error) {
	return requestBilling[BillingPlansResponse](ctx, c, "/plans", nil)
}

func (c *Client) BillingStatus(ctx context.Context, id string) (
	*BillingStatusResponse, *BillingOperationView, int, error) {
	if id == "" {
		account, status, err := requestBilling[BillingStatusResponse](ctx, c, "/status", nil)
		return account, nil, status, err
	}
	op, status, err := c.billingOperation(ctx, id, false)
	return nil, op, status, err
}

func (c *Client) BillingQuote(ctx context.Context, plan string) (*BillingOperationView, int, error) {
	if !ValidBillingPlan(plan) {
		return nil, 0, &BillingValidationError{"INVALID_PLAN"}
	}
	return requestBilling[BillingOperationView](ctx, c, "/quotes", map[string]string{"plan": plan})
}

func (c *Client) BillingUpgrade(ctx context.Context, id string) (*BillingOperationView, int, error) {
	return c.billingOperation(ctx, id, true)
}

func (c *Client) billingOperation(ctx context.Context, id string, execute bool) (*BillingOperationView, int, error) {
	suffix, invalid := "", "INVALID_OPERATION"
	var body any
	if execute {
		suffix, invalid, body = "/execute", "INVALID_QUOTE", struct{}{}
	}
	if !ValidBillingID(id) {
		return nil, 0, &BillingValidationError{invalid}
	}
	op, status, err := requestBilling[BillingOperationView](ctx, c, "/operations/"+id+suffix, body)
	if err == nil && !strings.EqualFold(op.OperationID, id) {
		err = invalidBillingResponse()
	}
	return op, status, err
}

// BillingValidationError contains only a fixed public category, never provider data.
type BillingValidationError struct{ Kind string }

func (e *BillingValidationError) Error() string { return "invalid billing protocol or configuration" }

type BillingTransportError struct{}

func (e *BillingTransportError) Error() string { return "billing transport failed" }

var billingIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-([0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`)
var billingCurrencyPattern = regexp.MustCompile(`^[a-zA-Z]{3}$`)
var billingMonthPattern = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

func ValidBillingID(value string) bool { return billingIDPattern.MatchString(value) }

func oneOf[T comparable](value T, allowed ...T) bool { return slices.Contains(allowed, value) }

func ValidBillingPlan(plan string) bool { return oneOf(plan, "pro", "ultimate") }

const BillingManualReview = "BILLING_MANUAL_REVIEW_REQUIRED"

func BillingReason(reason string) string {
	if oneOf(reason,
		"AGENT_BILLING_AUTH_REQUIRED", "AGENT_BILLING_NOT_ENABLED", "BILLING_RATE_LIMITED", "BILLING_UNAVAILABLE",
		"BILLING_AUTHORIZATION_REQUIRED", "PAYMENT_SETUP_REQUIRED", "PAYMENT_ACTION_REQUIRED", "PAYMENT_FAILED",
		"QUOTE_EXPIRED", "PAYMENT_OUTCOME_UNKNOWN", "ENTITLEMENT_SYNC_PENDING", "CURRENT_ENTITLEMENT_UNAVAILABLE",
		BillingManualReview, "BILLING_PENDING") {
		return reason
	}
	return "BILLING_UNAVAILABLE"
}

// No credentials, fragments, encoded paths or additional query parameters.
func billingLink(raw, key string) (*url.URL, string) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.RawPath != "" {
		return nil, ""
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) > 1 || len(q) == 1 && (len(q[key]) != 1 || q.Get(key) == "") {
		return nil, ""
	}
	return u, q.Get(key)
}

func safeBillingOwnerURL(raw, base string) string {
	u, id := billingLink(raw, "registration")
	if u == nil || u.Path != "/agent/billing" || !ValidBillingID(id) {
		return ""
	}
	official := u.Scheme == "https" && oneOf(u.Host, "www.ttsbuddy.com", "ttsbuddy.com")
	trusted := u.Scheme == "https" || u.Scheme == "http" && isLoopbackHost(u.Hostname())
	if !official && (!trusted || !sameOrigin(u, apiOrigin(base))) {
		return ""
	}
	u.RawQuery = "registration=" + id
	return u.String()
}

var invoicePath = regexp.MustCompile(`^/i/[A-Za-z0-9_/-]+$`)

func safeBillingInvoiceURL(raw string) string {
	u, s := billingLink(raw, "s")
	if u == nil || u.Scheme != "https" || u.Host != "invoice.stripe.com" || !invoicePath.MatchString(u.Path) {
		return ""
	}
	if !oneOf(s, "", "ap") {
		return ""
	}
	return u.String()
}

func billingSupportOperation(raw string) string {
	u, subject := billingLink(raw, "subject")
	if u == nil || u.Scheme != "mailto" || u.Opaque != "support@ttsbuddy.com" || u.Host != "" || u.Path != "" {
		return ""
	}
	id, ok := strings.CutPrefix(subject, "Billing operation ")
	if ok && ValidBillingID(id) {
		return id
	}
	return ""
}

func BillingManualReviewAction(operationID string) *BillingAction {
	if !ValidBillingID(operationID) {
		return nil
	}
	return &BillingAction{Type: "contact_support",
		URL: "mailto:support@ttsbuddy.com?subject=Billing%20operation%20" + operationID}
}

func SanitizeBillingAction(action *BillingAction, base string, reasons ...string) *BillingAction {
	if action == nil {
		return nil
	}
	if a := action.Argv; len(a) > 0 {
		if action.Type != "billing_status" || action.URL != "" || len(a) != 5 || !ValidBillingID(a[4]) ||
			!slices.Equal(a[:4], []string{"ttsbuddy", "billing", "status", "--operation"}) {
			return nil
		}
		return &BillingAction{Type: action.Type, Argv: slices.Clone(a)}
	}
	raw := action.URL
	switch action.Type {
	case "contact_support":
		if len(reasons) == 1 && reasons[0] == BillingManualReview {
			return BillingManualReviewAction(billingSupportOperation(raw))
		}
	case "payment_action_required", "owner_billing_authorization":
		safe := safeBillingOwnerURL(raw, base)
		if safe == "" && action.Type == "payment_action_required" {
			safe = safeBillingInvoiceURL(raw)
		}
		if safe != "" {
			return &BillingAction{Type: action.Type, URL: safe}
		}
	}
	return nil
}

func validBillingTerms(currency, interval, tax string) bool {
	return interval == "month" && billingCurrencyPattern.MatchString(currency) &&
		oneOf(tax, "inclusive", "exclusive", "unspecified")
}

func validBillingDate(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

// An empty value retains the API reason. Only listed states are accepted.
var billingStates = map[string]string{
	"quoted": "", "processing": "", "syncing": "", "cancelled": "", "unknown": "",
	"requires_action": "PAYMENT_ACTION_REQUIRED",
	"payment_pending": "PAYMENT_ACTION_REQUIRED",
	"failed":          "PAYMENT_FAILED",
	"expired":         "QUOTE_EXPIRED",
	"succeeded":       "CURRENT_ENTITLEMENT_UNAVAILABLE",
}

func validateBillingOperation(v *BillingOperationView, base string) bool {
	fallback, known := billingStates[v.State]
	if !known || !ValidBillingID(v.OperationID) || !ValidBillingPlan(v.TargetPlan) ||
		v.EntitlementReady && (v.State != "succeeded" || v.Reason == BillingManualReview) {
		return false
	}
	// A manual review overrides even a historical success.
	if !v.EntitlementReady && fallback != "" && v.Reason != BillingManualReview {
		v.Reason = fallback
	} else if v.Reason != "" {
		v.Reason = BillingReason(v.Reason)
	}
	v.Action = SanitizeBillingAction(v.Action, base, v.Reason)
	if a := v.Action; a != nil {
		if a.Type == "contact_support" && !strings.EqualFold(billingSupportOperation(a.URL), v.OperationID) ||
			a.Type == "billing_status" && !strings.EqualFold(a.Argv[4], v.OperationID) {
			v.Action = nil
		}
	}
	q := v.Quote
	return q == nil || validBillingDate(q.ExpiresAt) && validBillingTerms(q.Currency, q.Interval, q.TaxBehavior)
}

func validateBillingResponse(value any, base string) error {
	var valid bool
	switch v := value.(type) {
	case *BillingOperationView:
		valid = validateBillingOperation(v, base)
	case *BillingPlansResponse:
		valid = v.Plans != nil
		for i := range v.Plans {
			p := &v.Plans[i]
			valid = valid && ValidBillingPlan(p.Name) && validBillingTerms(p.Currency, p.Interval, p.TaxBehavior)
			// Never display the provider's label.
			p.DisplayName = "Ultimate"
			if p.Name == "pro" {
				p.DisplayName = "Pro"
			}
		}
	case *BillingStatusResponse:
		auth := &v.Authorization
		valid = ValidBillingID(v.RegistrationID) && oneOf(v.Source.Tier, "free", "pro", "ultimate", "enterprise") &&
			oneOf(v.Source.Status, "active", "trialing", "canceled", "past_due", "unpaid", "incomplete",
				"incomplete_expired", "paused", "unknown") && billingMonthPattern.MatchString(v.Usage.Month) &&
			oneOf(auth.State, "awaiting_setup", "active", "reserved", "consumed", "revoked", "expired") &&
			(auth.ExpiresAt == "" || validBillingDate(auth.ExpiresAt))
		auth.OwnerActionURL = safeBillingOwnerURL(auth.OwnerActionURL, base)
		for i := range v.Operations {
			valid = validateBillingOperation(&v.Operations[i], base) && valid
		}
	}
	if !valid {
		return invalidBillingResponse()
	}
	return nil
}
