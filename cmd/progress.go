package cmd

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
)

var progressLabels = map[string]string{"queued": "Queued", "finalizing": "Finalizing audio"}

func renderProgress(resp *api.TTSResponse, elapsed time.Duration) string {
	label := "Processing"
	if resp != nil && resp.Progress != nil {
		p := resp.Progress
		if p.Percent != nil {
			label = fmt.Sprintf("Processing %d%%", *p.Percent)
		} else {
			label = cmp.Or(progressLabels[strings.ToLower(strings.TrimSpace(p.Phase))], "Processing audio")
		}
	}
	return fmt.Sprintf("%s... (%s)", label, elapsed.Round(time.Second))
}

func renderTranslationMeta(resp *api.TTSResponse) {
	if resp == nil || resp.Meta == nil {
		return
	}
	m := resp.Meta
	if m.Source != "webpage" || m.Translated == nil {
		return
	}
	if *m.Translated {
		stderrMsg("Translated %s -> %s\n", cmp.Or(m.SourceLanguage, "source"), cmp.Or(m.TargetLanguage, "target"))
	} else if m.TargetLanguage != "" {
		stderrMsg("No translation needed (%s)\n", m.TargetLanguage)
	} else {
		stderrMsg("No translation needed\n")
	}
}

func renderCompletionSummary(resp *api.TTSResponse, downloadedBytes int64) {
	if flagJSON || flagQuiet || resp == nil {
		return
	}
	if resp.JobID != "" {
		stderrMsg("Job ID: %s\n", resp.JobID)
	}
	if seconds, ok := speechLengthSeconds(resp); ok {
		stderrMsg("Speech length: %s%s\n", formatDuration(seconds), metadataSourceSuffix(durationSource(resp)))
	}
	if size, ok := mp3SizeBytes(resp, downloadedBytes); ok {
		stderrMsg("MP3 size: %s%s\n", formatBytes(size), metadataSourceSuffix(fileSizeSource(resp, downloadedBytes)))
	}
	if cps, ok := generationCharsPerSecond(resp); ok {
		stderrMsg("Generation speed: %.0f chars/sec\n", cps)
	}
}

func speechDuration(resp *api.TTSResponse) (*float64, string) {
	if resp != nil {
		if stats := resp.Stats; stats != nil && stats.SpeechLengthSeconds != nil {
			return stats.SpeechLengthSeconds, stats.DurationSource
		}
		if audio := resp.Audio; audio != nil && audio.DurationSeconds != nil {
			return audio.DurationSeconds, audio.DurationSource
		}
	}
	return nil, ""
}

func speechLengthSeconds(resp *api.TTSResponse) (float64, bool) {
	if seconds, _ := speechDuration(resp); seconds != nil {
		return *seconds, true
	}
	return 0, false
}

func durationSource(resp *api.TTSResponse) string {
	_, source := speechDuration(resp)
	return normalizeMetadataSource(source)
}

func mp3SizeBytes(resp *api.TTSResponse, downloadedBytes int64) (int64, bool) {
	if downloadedBytes > 0 {
		return downloadedBytes, true
	}
	if s := resp.Stats; s != nil && s.FileSizeBytes != nil && *s.FileSizeBytes > 0 {
		return *s.FileSizeBytes, true
	}
	if a := resp.Audio; a != nil && a.FileSizeBytes != nil && *a.FileSizeBytes > 0 {
		return *a.FileSizeBytes, true
	}
	return 0, false
}

func fileSizeSource(resp *api.TTSResponse, downloadedBytes int64) string {
	if downloadedBytes > 0 {
		return "local"
	}
	if resp != nil {
		if s := resp.Stats; s != nil && s.FileSizeBytes != nil {
			return normalizeMetadataSource(s.FileSizeSource)
		}
		if a := resp.Audio; a != nil && a.FileSizeBytes != nil {
			return normalizeMetadataSource(a.FileSizeSource)
		}
	}
	return "unknown"
}

var metadataSuffix = map[string]string{
	"estimated":      " (estimated)",
	"provider":       " (provider-reported)",
	"content_length": " (content length)",
	"local":          " (downloaded)",
}

func normalizeMetadataSource(source string) string {
	if metadataSuffix[source] == "" {
		return "unknown"
	}
	return source
}

func metadataSourceSuffix(source string) string {
	return cmp.Or(metadataSuffix[source], " (source unknown)")
}

func generationCharsPerSecond(resp *api.TTSResponse) (float64, bool) {
	if s := resp.Stats; s != nil && s.GenerationCharsPerSecond != nil && *s.GenerationCharsPerSecond > 0 {
		return *s.GenerationCharsPerSecond, true
	}
	return 0, false
}

func formatDuration(seconds float64) string {
	n := int(math.Round(seconds))
	if n < 60 {
		return fmt.Sprintf("%ds", n)
	}
	if n < 3600 {
		return fmt.Sprintf("%dm%ds", n/60, n%60)
	}
	return fmt.Sprintf("%dh%dm%ds", n/3600, n/60%60, n%60)
}

func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	value := float64(bytes)
	for _, suffix := range []string{"KB", "MB", "GB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f TB", value/unit)
}
