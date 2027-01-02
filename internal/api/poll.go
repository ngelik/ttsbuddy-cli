package api

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// PollProgress is internal to the polling loop. It never changes CLI JSON.
type PollProgress struct {
	Completed  int
	Total      int
	Explicit   bool
	AdaptiveV2 bool
	V3Seconds  int
	AssemblyV1 bool
}

func (r *TTSResponse) raisePollFloor(seconds int) {
	if seconds > 0 && int64(seconds) <= maxParsedRetryAfterSeconds &&
		(r.RetryAfterSeconds == nil || seconds > *r.RetryAfterSeconds) {
		r.RetryAfterSeconds = &seconds
	}
}

// Decode the optional scheduling fields independently. Invalid hints must
// not hide an accepted job or opt an older server into faster polling.
func decodeTTSResponse(data []byte, status int, out *TTSResponse) error {
	if status != http.StatusAccepted && status != http.StatusTooManyRequests {
		return json.Unmarshal(data, out)
	}
	wire := struct {
		*TTSResponse
		Minimum  json.RawMessage `json:"retry_after_seconds"`
		Interval json.RawMessage `json:"poll_interval_seconds"`
		Version  json.RawMessage `json:"polling_version"`
		Details  *struct {
			Progress
			Phase     json.RawMessage `json:"phase"`
			Percent   json.RawMessage `json:"percent"`
			Completed json.RawMessage `json:"completed_parts"`
			Total     json.RawMessage `json:"total_parts"`
		} `json:"progress"`
	}{TTSResponse: out}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if status == http.StatusTooManyRequests && string(wire.Version) != `"adaptive-v3"` {
		return json.Unmarshal(data, out)
	}
	if minimum, err := strconv.Atoi(string(wire.Minimum)); err == nil && minimum >= 0 && int64(minimum) <= maxParsedRetryAfterSeconds {
		out.RetryAfterSeconds = &minimum
	}
	// Compare the raw pair before combining floors. A longer interval must
	// never validate a mismatched hint, including on throttled responses.
	v3 := string(wire.Version) == `"adaptive-v3"` && out.RetryAfterSeconds != nil &&
		string(wire.Minimum) == string(wire.Interval)
	if string(wire.Version) == `"adaptive-v3"` {
		if seconds, err := strconv.Atoi(string(wire.Interval)); err == nil {
			out.raisePollFloor(seconds)
		}
		if !v3 || *out.RetryAfterSeconds < 2 {
			out.raisePollFloor(5)
			v3 = false
		}
	}
	if status == http.StatusTooManyRequests {
		return nil
	}
	p := wire.Details
	if p == nil {
		return nil
	}
	// Bad optional scheduling data must not invalidate an accepted job.
	if err := json.Unmarshal(p.Phase, &p.Progress.Phase); err != nil {
		p.Progress.Phase = ""
	}
	if percent, err := strconv.Atoi(string(p.Percent)); err == nil {
		p.Progress.Percent = &percent
	}
	out.Progress = &p.Progress
	if !out.Success || out.Status != "processing" || out.Error != nil || out.AudioURL != "" {
		return nil
	}
	if v3 && p.Progress.Phase == "queued" {
		out.PollV3 = *out.RetryAfterSeconds >= 2 && *out.RetryAfterSeconds <= 15
	}
	total, err := strconv.Atoi(string(p.Total))
	if err != nil || total < 1 || total > 4096 {
		return nil
	}
	// Retain even a previous one-part total to disqualify changing counts.
	out.PollTotal = total
	if wire.Version != nil {
		// A v2 hint must be explicit. Unknown versions cannot fall through to
		// the separate five-second multipart protocol.
		if string(wire.Minimum) == "2" && string(wire.Interval) == "2" || v3 && *out.RetryAfterSeconds == 3 {
			completed, err := strconv.Atoi(string(p.Completed))
			percent := p.Progress.Percent
			final := (p.Progress.Phase == "assembling" || p.Progress.Phase == "finalizing") &&
				completed == total && percent != nil && *percent == 99
			rendering := p.Progress.Phase == "rendering" && percent != nil &&
				((total == 1 && completed == 0 && *percent == 0) ||
					(total == 2 && completed == 1 && *percent == 50))
			if err == nil && v3 && total <= 2 && (final || rendering) {
				out.Poll = &PollProgress{Completed: completed, Total: total, Explicit: true, V3Seconds: *out.RetryAfterSeconds}
			} else if err == nil && string(wire.Version) == `"assembly-v1"` && total == 2 && final {
				out.Poll = &PollProgress{Completed: completed, Total: total, Explicit: true, AssemblyV1: true}
			} else if err == nil && string(wire.Version) == `"adaptive-v2"` && (final || rendering) {
				out.Poll = &PollProgress{Completed: completed, Total: total, Explicit: true, AdaptiveV2: true}
			}
		}
		return nil
	}
	if total < 3 {
		if total == 2 && string(p.Completed) == "2" &&
			(p.Progress.Phase == "assembling" || p.Progress.Phase == "finalizing") && string(p.Percent) == "99" &&
			string(wire.Minimum) == "2" && string(wire.Interval) == "2" {
			out.Poll = &PollProgress{Completed: 2, Total: 2, Explicit: true}
		}
		return nil
	}
	completed, err := strconv.Atoi(string(p.Completed))
	if err != nil || completed < 0 || completed > total {
		return nil
	}
	switch p.Progress.Phase {
	case "rendering", "dispatching":
		if completed == total {
			return nil
		}
	case "assembling", "finalizing":
		if completed != total {
			return nil
		}
	default:
		return nil
	}
	out.Poll = &PollProgress{
		Completed: completed, Total: total,
		Explicit: string(wire.Interval) == "5" && out.RetryAfterSeconds != nil && *out.RetryAfterSeconds > 0,
	}
	return nil
}
