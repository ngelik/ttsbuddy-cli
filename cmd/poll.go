package cmd

import (
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

type pollWindow struct {
	total            int
	done             int
	adaptive         bool
	originalDeadline time.Time
	cadence          time.Duration
}

// Shorten only local backoff on an explicit, advancing status GET.
// A missing hint or stalled progress retains the normal retry policy.
func (w *pollWindow) next(previous time.Duration, resp *api.TTSResponse) (time.Duration, *int) {
	// A single extra GET borrows time from the ordinary wait. A miss must
	// restore both its absolute deadline and the pre-existing backoff sequence.
	if !w.originalDeadline.IsZero() {
		remaining := time.Until(w.originalDeadline)
		w.originalDeadline = time.Time{}
		floor, hint := nextStatusDelay(previous, resp)
		if remaining > floor {
			return remaining, nil
		}
		return floor, hint
	}
	if w.cadence != 0 {
		previous = w.cadence
		w.cadence = 0
	}
	delay, hint := nextStatusDelay(previous, resp)
	if w.adaptive && resp != nil && resp.PollTotal != 0 && resp.PollTotal != 2 {
		w.adaptive = false
	}
	if resp == nil || resp.Poll == nil {
		return delay, hint
	}
	p := resp.Poll
	if p.Total == 2 {
		// Consume a qualifying observation even when a longer HTTP floor
		// suppresses the early GET. Repeated 2/2 reports cannot renew it.
		eligible := w.adaptive && p.Explicit && p.Completed == 2
		w.adaptive = false
		// The first ordinary sleep after submission is too short to fit
		// a two-second check, three seconds of HTTP time and a five-second
		// fallback floor. Leave that first 7.5-second wait unchanged.
		if eligible && delay >= 10*time.Second &&
			resp.RetryAfterSeconds != nil && *resp.RetryAfterSeconds == 2 {
			w.originalDeadline = time.Now().Add(delay)
			w.cadence = delay
			return 2 * time.Second, resp.RetryAfterSeconds
		}
		return delay, hint
	}
	if w.total != 0 && w.total != p.Total {
		return delay, hint
	}
	w.total = p.Total
	if p.Completed <= w.done {
		return delay, hint
	}
	w.done = p.Completed
	if !p.Explicit || p.Total-p.Completed > 2 || delay <= 5*time.Second {
		return delay, hint
	}
	if floor := resp.RetryAfterSeconds; floor != nil && *floor >= 5 {
		return time.Duration(*floor) * time.Second, floor
	}
	return 5 * time.Second, nil
}
