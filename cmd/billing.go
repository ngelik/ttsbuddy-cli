package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/spf13/cobra"
)

var billingPlan, billingQuoteID, billingOperationID string

var billingCmd = &cobra.Command{Use: "billing", Short: "Inspect and explicitly execute agent billing operations"}

const (
	planHelp   = "Use --plan pro or --plan ultimate."
	quoteHelp  = "Use the operation ID returned by ttsbuddy billing quote."
	statusHelp = "Run ttsbuddy billing status"
	reviewHelp = "Contact support about this operation and wait for review before " +
		"attempting another purchase or resuming synthesis."
	manualReview = api.BillingManualReview
)

func billingCommand(name, short string, run func(context.Context) error) *cobra.Command {
	return newCommand(name, short, noArgs, func(cmd *cobra.Command, _ []string) error { return run(cmd.Context()) })
}

var billingPlansCmd = billingCommand("plans", "List eligible monthly billing plans", runBillingPlans)
var billingStatusCmd = billingCommand("status", "Show billing authorization, quota and operation status",
	runBillingStatus)
var billingQuoteCmd = billingOption("quote", "Create a read-only quote for one eligible upgrade",
	&billingPlan, "plan", "target monthly plan (pro or ultimate)", planHelp, runBillingQuote)
var billingUpgradeCmd = billingOption("upgrade", "Explicitly execute one server-owned billing quote",
	&billingQuoteID, "quote", "server-created quote operation ID", quoteHelp, runBillingUpgrade)

func billingOption(use, short string, value *string, name, usage, help string, run func(context.Context, string) error) *cobra.Command {
	c := billingCommand(use, short, func(ctx context.Context) error {
		if strings.TrimSpace(*value) == "" {
			return cliError(2, "--"+name+" is required", strings.ToUpper(name)+"_REQUIRED", help, false)
		}
		return run(ctx, *value)
	})
	c.Flags().StringVar(value, name, "", usage)
	return c
}

func init() {
	billingStatusCmd.Flags().StringVar(&billingOperationID, "operation", "",
		"show one operation instead of account status")
	billingCmd.AddCommand(billingPlansCmd, billingStatusCmd, billingQuoteCmd, billingUpgradeCmd)
	rootCmd.AddCommand(billingCmd)
}

func billingClient() (*api.Client, error) {
	if resolvedCfg == nil {
		return nil, cliError(1, "config not loaded", "INVALID_CONFIGURATION", "Run ttsbuddy doctor.", false)
	}
	if strings.TrimSpace(resolvedCfg.APIKey) == "" {
		missing := cliError(2, "Billing requires an approved agent session credential.",
			"AGENT_BILLING_AUTH_REQUIRED",
			"Use a ttsa_ agent session from "+agentAuthURL+"; "+
				"supply it with --key or TTSBUDDY_API_KEY.", false)
		missing.action = requiredAction(actionAuthenticate, "agent_session_credential")
		return nil, missing
	}
	return api.NewClient(resolvedCfg.APIURL, resolvedCfg.APIKey, Version), nil
}

func billingMinorAmount(value *int) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprint(*value)
}

func emitBilling(value any) error {
	// Restore execution context for suggested status commands, including nested ones.
	contextualize := func(op *api.BillingOperationView) {
		a := billingActionFromAPI(op.Action, op.Reason)
		op.Action = nil
		if a != nil {
			op.Action = &api.BillingAction{Type: a.Type, URL: a.URL, Argv: a.Argv}
		}
	}
	switch v := value.(type) {
	case *api.BillingStatusResponse:
		for i := range v.Operations {
			contextualize(&v.Operations[i])
		}
	case *api.BillingOperationView:
		contextualize(v)
	}
	if flagJSON {
		return display.PrintJSON(value)
	}
	var output strings.Builder
	write := func(format string, args ...any) { _, _ = fmt.Fprintf(&output, format, args...) }
	switch v := value.(type) {
	case *api.BillingPlansResponse:
		for _, p := range v.Plans {
			write("%s\t%s %s\t%s\t%d\n", p.Name, p.Currency, p.Interval, p.TaxBehavior, p.RecurringUnitAmount)
		}
	case *api.BillingStatusResponse:
		u := v.Usage
		write("registration: %s\nsource: %s (%s)\nusage: %.2f used",
			v.RegistrationID, v.Source.Tier, v.Source.Status, u.TTSMinutesUsed)
		if u.UnlimitedMinutes {
			write(", unlimited")
		} else if u.ProjectedRemainingMinutes != nil {
			write(", %.2f remaining", *u.ProjectedRemainingMinutes)
		}
		write("\nauthorization: %s\n", v.Authorization.State)
		if url := v.Authorization.OwnerActionURL; url != "" {
			write("action: %s\n", url)
		}
		write("operations: %d\n", len(v.Operations))
	case *api.BillingOperationView:
		write("%s: %s (%s)\ncurrent entitlement ready: %t\n", v.OperationID, v.State, v.TargetPlan, v.EntitlementReady)
		if q := v.Quote; q != nil {
			write("quote (minor currency units): %s %d subtotal, tax %s, total %s, renewal %d/%s, estimate=%t\n",
				q.Currency, q.ImmediateSubtotalMinor, billingMinorAmount(q.ImmediateTaxMinor),
				billingMinorAmount(q.ImmediateTotalMinor),
				q.RecurringBaseMinor, q.Interval, q.AmountIsEstimate)
		}
		if v.Action != nil && v.Action.URL != "" {
			write("action: %s\n", v.Action.URL)
		}
	}
	_, err := os.Stdout.WriteString(output.String())
	return err
}

func billingResult(result any, err error, id string) error {
	if err != nil {
		return classifyBillingCLIError(err, id, false)
	}
	return emitBilling(result)
}

func runBillingPlans(ctx context.Context) error {
	c, err := billingClient()
	if err != nil {
		return err
	}
	plans, _, err := c.BillingPlans(ctx)
	return billingResult(plans, err, "")
}

func runBillingStatus(ctx context.Context) error {
	c, err := billingClient()
	if err != nil {
		return err
	}
	account, op, _, err := c.BillingStatus(ctx, billingOperationID)
	if op != nil {
		return billingResult(op, err, billingOperationID)
	}
	return billingResult(account, err, billingOperationID)
}

func runBillingQuote(ctx context.Context, plan string) error {
	if !api.ValidBillingPlan(plan) {
		return cliError(2, "--plan must be pro or ultimate", "INVALID_PLAN", planHelp, false)
	}
	c, err := billingClient()
	if err != nil {
		return err
	}
	quote, _, err := c.BillingQuote(ctx, plan)
	return billingResult(quote, err, "")
}

func billingOwnerRequired(reason string) bool {
	return reason == "PAYMENT_ACTION_REQUIRED" || reason == "BILLING_AUTHORIZATION_REQUIRED" ||
		reason == "PAYMENT_SETUP_REQUIRED"
}

func runBillingUpgrade(ctx context.Context, id string) error {
	if !api.ValidBillingID(id) {
		return cliError(2, "--quote must be a server-created operation ID",
			"INVALID_QUOTE", quoteHelp, false)
	}
	c, err := billingClient()
	if err != nil {
		return err
	}
	op, _, err := c.BillingUpgrade(ctx, id)
	if err != nil {
		return classifyBillingCLIError(err, id, true)
	}
	next := statusHelp + " --operation " + id + "."
	var failure *exitError
	switch {
	case op == nil:
		return structuredExitError(1, "billing upgrade returned no operation", "BILLING_ERROR",
			"BILLING_UNAVAILABLE", next, true, 0)
	case op.Reason == manualReview:
		failure = structuredExitError(1, "This billing operation requires manual support review.", "BILLING_ERROR",
			manualReview, reviewHelp, false, 0)
		failure.action = billingActionFromAPI(api.BillingManualReviewAction(id), manualReview)
	case op.State == "succeeded":
		if op.EntitlementReady {
			return emitBilling(op)
		}
		failure = structuredExitError(1,
			"The historical billing operation succeeded, but current entitlement is unavailable.",
			"BILLING_ERROR", "CURRENT_ENTITLEMENT_UNAVAILABLE",
			"Inspect current account billing status before requesting a new quote or resuming synthesis.", false, 0)
		failure.action = billingStatusAction("")
	default:
		reason := api.BillingReason(op.Reason)
		failure = structuredExitError(1, "billing upgrade is not complete", "BILLING_PENDING", reason, next, true, 0)
		switch op.State {
		case "expired", "failed", "cancelled":
			failure.errorCode = "BILLING_TERMINAL"
			failure.msg = "billing upgrade ended without entitlement"
			failure.nextAction = "Request a new quote after resolving the billing state."
			failure.retryable = false
		}
		if billingOwnerRequired(reason) {
			failure.nextAction = "Complete the owner billing action before checking operation status."
			failure.retryable = false
		}
		failure.action = billingActionFromAPI(op.Action, op.Reason)
		if failure.action == nil {
			failure.action = billingStatusAction(id)
		}
	}
	if flagJSON {
		failure.jsonPayload = billingErrorPayload(failure, op)
	}
	return failure
}

func billingErrorPayload(err *exitError, operation *api.BillingOperationView) api.CLIError {
	payload := structuredErrorPayload(err)
	if operation != nil {
		payload.Error.Details = map[string]any{"operation_id": operation.OperationID, "state": operation.State}
	}
	return payload
}

func classifyBillingCLIError(err error, id string, executing bool) error {
	e := structuredExitError(1, "Billing request failed.", "BILLING_ERROR", "TRANSPORT_ERROR", statusHelp, false, 0)
	var invalid *api.BillingValidationError
	if errors.As(err, &invalid) {
		e.msg = "Invalid billing response or configuration."
		e.reason = invalid.Kind
		e.nextAction = "Check configuration and the billing API contract before retrying."
		if api.ValidBillingID(id) {
			e.action = billingStatusAction(id)
			e.nextAction = "Check operation status before attempting execution again."
		}
		return e
	}
	if id != "" {
		e.nextAction += " --operation " + id
	}
	h, ok := err.(*api.BillingHTTPError)
	if !ok {
		e.retryable = !executing || id == ""
		if id == "" {
			e.nextAction = "Retry the same billing command."
		} else {
			e.nextAction += "."
			e.action = billingStatusAction(id)
			if executing {
				e.reason = "EXECUTION_OUTCOME_UNKNOWN"
			}
		}
		return e
	}
	e.reason = api.BillingReason(h.Reason)
	e.retryable = h.StatusCode == http.StatusTooManyRequests || h.StatusCode >= 500 && !executing
	e.action = billingActionFromAPI(h.Action, h.Reason)
	switch {
	case e.reason == "AGENT_BILLING_AUTH_REQUIRED":
		e.nextAction = "Use a ttsa_ agent session from the approved owner registration; see " + agentAuthURL
		e.action = requiredAction(actionAuthenticate, "agent_session_credential")
	case billingOwnerRequired(e.reason):
		e.retryable = false
		e.nextAction = "Complete the owner billing action before retrying."
		if e.action == nil {
			e.action = accountAction("")
		}
	case e.reason == manualReview:
		e.retryable = false
		e.nextAction = reviewHelp
		review := api.BillingManualReviewAction(id)
		if review != nil {
			e.action = billingActionFromAPI(review, manualReview)
		}
		if e.action == nil {
			e.action = requiredAction("contact_support", "billing_operation_id")
		}
		if review != nil {
			e.details = map[string]any{"operation_id": id}
		}
		e.jsonPayload = structuredErrorPayload(e)
	}
	if id != "" && e.action == nil {
		e.action = billingStatusAction(id)
	}
	return e
}
