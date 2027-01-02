package cmd

import (
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

type pollWindow struct {
	total            int
	done             int
	adaptive         bool
	v3               bool
	recoverRendering bool
	observedTotal    int
	checked          bool
	roundTrip        time.Duration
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
		// Honor a shorter floor on a miss only when the provider confirms
		// the same protocol and part count. Never advance the original deadline.
		fresh := w.recoverRendering && resp != nil && resp.Poll != nil && resp.Poll.Total == w.observedTotal
		switch {
		case fresh && w.v3 && resp.Poll.V3Seconds > 0 && resp.RetryAfterSeconds != nil:
			floor, hint = time.Duration(*resp.RetryAfterSeconds)*time.Second, resp.RetryAfterSeconds
		case !fresh || w.v3 || !resp.Poll.AdaptiveV2:
			floor = max(floor, 5*time.Second)
		}
		w.recoverRendering = false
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
	if w.v3 && delay < 5*time.Second {
		// The ordinary service minimum still applies if a short first
		// interval is followed by a missing, stale or malformed hint.
		delay, hint = 5*time.Second, nil
	}
	first := !w.checked
	w.checked = true
	if w.adaptive && resp != nil && resp.PollTotal > 0 {
		if w.observedTotal != 0 && w.observedTotal != resp.PollTotal {
			w.adaptive = false
		}
		w.observedTotal = resp.PollTotal
	}
	if resp == nil || resp.Poll == nil {
		return delay, hint
	}
	p := resp.Poll
	if p.V3Seconds > 0 {
		// A scheduled rendering check can arrive after more than one GET.
		// The server verifies the observation and timing window. Limit one
		// borrowed check across all phases, and honor a higher HTTP floor.
		if !w.adaptive || !w.v3 || w.roundTrip > 2*time.Second ||
			resp.RetryAfterSeconds == nil || *resp.RetryAfterSeconds != p.V3Seconds {
			return delay, hint
		}
		w.cadence = delay
		w.originalDeadline = time.Now().Add(w.cadence)
		w.adaptive = false
		w.recoverRendering = true
		return time.Duration(p.V3Seconds) * time.Second, resp.RetryAfterSeconds
	}
	if p.AdaptiveV2 || p.AssemblyV1 {
		// Rendering estimates apply only to the first pending result. A
		// stalled job may still qualify on a new finalization observation.
		final := p.Completed == p.Total
		if !w.adaptive || w.v3 || !p.Explicit || (!first && !final) {
			return delay, hint
		}
		if final {
			w.adaptive = false
		}
		// Reserve the measured HTTP duration and local recovery interval.
		// Keep the established five-second fallback after finalization.
		// Outside the measured pairs use the shorter assembly freshness window.
		recovery, freshness := 3*time.Second, 1500*time.Millisecond
		if final {
			recovery = 5 * time.Second
			if p.Total != 2 || delay >= 15*time.Second {
				freshness = 750 * time.Millisecond
			}
		}
		fits := w.roundTrip <= delay-2*time.Second-recovery && w.roundTrip <= freshness
		if p.AssemblyV1 {
			// Preserve the older two-part cadence during staged rollout.
			fits = delay >= 10*time.Second
		}
		if resp.RetryAfterSeconds != nil && *resp.RetryAfterSeconds == 2 && fits {
			w.adaptive = false
			w.recoverRendering = !final
			w.originalDeadline = time.Now().Add(delay)
			w.cadence = delay
			return 2 * time.Second, resp.RetryAfterSeconds
		}
		return delay, hint
	}
	if p.Total < 3 {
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
