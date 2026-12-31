package api

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// PollProgress is internal to the polling loop. It never changes CLI JSON.
type PollProgress struct {
	Completed int
	Total     int
	Explicit  bool
}

// Decode the optional scheduling fields independently. Invalid hints must
// not hide an accepted job or opt an older server into faster polling.
func decodeTTSResponse(data []byte, status int, out *TTSResponse) error {
	if status != http.StatusAccepted {
		return json.Unmarshal(data, out)
	}
	wire := struct {
		*TTSResponse
		Minimum  json.RawMessage `json:"retry_after_seconds"`
		Interval json.RawMessage `json:"poll_interval_seconds"`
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
	if minimum, err := strconv.Atoi(string(wire.Minimum)); err == nil && minimum >= 0 && int64(minimum) <= maxParsedRetryAfterSeconds {
		out.RetryAfterSeconds = &minimum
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
	total, err := strconv.Atoi(string(p.Total))
	if err != nil || total < 1 || total > 4096 {
		return nil
	}
	// Retain even a previous one-part total to disqualify changing counts.
	out.PollTotal = total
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
