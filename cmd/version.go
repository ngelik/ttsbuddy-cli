package cmd

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/spf13/cobra"
)

func resolveBuildMetadata(version, commit, date string, info *debug.BuildInfo, ok bool) (string, string, string) {
	if !ok || info == nil {
		return version, commit, date
	}
	if v := info.Main.Version; version == "dev" && v != "" && v != "(devel)" {
		version = v
	}
	for _, setting := range info.Settings {
		v := setting.Value
		switch {
		case v == "":
			continue
		case setting.Key == "vcs.revision" && commit == "none":
			commit = v[:min(7, len(v))]
		case setting.Key == "vcs.time" && date == "unknown":
			date = v
		}
	}
	return version, commit, date
}

func versionString() string {
	return fmt.Sprintf("ttsbuddy %s (%s, %s), %s", Version, Commit, Date, runtime.Version())
}

var versionCmd = newCommand("version", "Print version information", noArgs, func(cmd *cobra.Command, args []string) error {
	if !flagJSON {
		fmt.Println(versionString())
		return nil
	}
	info := map[string]any{"version": Version, "commit": Commit, "date": Date, "go": runtime.Version()}
	if api.CandidateAudioReady() {
		info["candidate_audio_ticket_v1"] = true
	}
	return display.PrintJSON(info)
})

func init() {
	rootCmd.AddCommand(versionCmd)
}
