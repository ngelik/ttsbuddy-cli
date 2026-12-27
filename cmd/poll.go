package cmd

import (
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

type pollWindow struct {
	total int
	done  int
}

// Shorten only local backoff on an explicit, advancing status GET.
// A missing hint or stalled progress retains the normal retry policy.
func (w *pollWindow) next(previous time.Duration, resp *api.TTSResponse) (time.Duration, *int) {
	delay, hint := nextStatusDelay(previous, resp)
	if resp == nil || resp.Poll == nil {
		return delay, hint
	}
	p := resp.Poll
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
