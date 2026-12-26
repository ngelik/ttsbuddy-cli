package api

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var safeVoiceRe = regexp.MustCompile(`[^a-z0-9_]`)

// sanitizeVoice strips any characters that could cause path traversal or
// unexpected filenames. Only lowercase alphanumeric and underscore survive.
func sanitizeVoice(voice string) string {
	return cmp.Or(safeVoiceRe.ReplaceAllString(voice, ""), "unknown")
}

// AutoFilename tries the unsuffixed voice first, then -2 through -999.
func AutoFilename(voice, outputDir string) string {
	now := time.Now()
	voice = sanitizeVoice(voice)
	base := "ttsbuddy-" + now.Format("20060102-150405") + "-" + voice
	for i := 1; i <= 999; i++ {
		name := base
		if i > 1 {
			name += fmt.Sprintf("-%d", i)
		}
		path := filepath.Join(outputDir, name+".mp3")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path
		}
	}
	return filepath.Join(outputDir, fmt.Sprintf("ttsbuddy-%d-%s.mp3", now.UnixNano(), voice))
}
