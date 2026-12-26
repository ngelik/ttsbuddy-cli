package display

import (
	"encoding/json"
	"fmt"
	"os"
)

var guidance = map[string]string{
	"INVALID_KEY":           "Invalid credential. Run either: ttsbuddy auth email or ttsbuddy auth browser. For automation, use: ttsbuddy config set key <your-key>",
	"INACTIVE_SUBSCRIPTION": "Subscription inactive. Reactivate at https://ttsbuddy.com/billing",
	"NO_API_ACCESS":         "Your plan does not include API access. Check your plan or contact support.",
	"RATE_LIMITED":          "Rate limited. Please wait and try again.",
	"USAGE_LIMIT_EXCEEDED":  "Monthly TTS minutes exhausted. Upgrade at https://ttsbuddy.com/billing",
	"INVALID_REQUEST":       "Invalid request. Check your input.",
	"TEXT_TOO_LONG":         "Input exceeds 500,000 characters. Split into smaller chunks.",
	"NOT_FOUND":             "Job not found. Check the job ID.",
	"FILE_EXPIRED":          "Audio file has expired. Submit a new request.",
	"TTS_PROVIDER_ERROR":    "TTS provider error. Try again later.",
	"INTERNAL_ERROR":        "Server error. Try again later.",
}

func ErrorGuidance(code string) string { return guidance[code] }

// PrintError writes an error message to stderr.
func PrintError(msg string) {
	fmt.Fprintln(os.Stderr, "Error:", msg)
}

// PrintSuccess writes a success message to stderr.
func PrintSuccess(msg string) {
	fmt.Fprintln(os.Stderr, msg)
}

// PrintJSON writes a value as indented JSON to stdout.
func PrintJSON(v interface{}) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
