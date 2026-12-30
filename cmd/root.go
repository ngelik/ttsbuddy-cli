package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/spf13/cobra"
)

// Build-time variables set via -ldflags.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

const authMethodSuggestion = "Run either: ttsbuddy auth email or ttsbuddy auth browser"

const missingAPIKeyMessage = "no credential configured. " + authMethodSuggestion + ". For CI or automation, create a permanent key at https://ttsbuddy.com/dashboard and run: ttsbuddy config set key <your-key>"

// Global flag values.
var (
	flagAPIKey, flagConfigDir, flagExecutionContext string
	flagJSON, flagQuiet                             bool
	configDirOverrideErr                            error
)

// Resolved config available to all commands after PersistentPreRunE.
var resolvedCfg *config.ResolvedConfig

var resolvedExecutionContext = "unknown"

func resolveExecutionContext(flagValue, envValue string, flagSet bool) (string, error) {
	if flagSet {
		envValue = flagValue
	}
	value := strings.TrimSpace(envValue)
	context := strings.ToLower(value)
	if context == "" || context == "unknown" {
		return "unknown", nil
	}
	switch name := strings.TrimSuffix(context, "_declared"); name {
	case "human", "agent", "automation":
		return name + "_declared", nil
	}
	return "", fmt.Errorf("invalid execution context %q; use unknown, human, agent, or automation", value)
}

var rootCmd = &cobra.Command{
	Use:   "ttsbuddy",
	Short: "TTSBuddy CLI — convert text to speech",
	Long: `A command-line tool for converting text to speech using the TTSBuddy API.

English and Russian account narration: automatic delivery, poetry, dialogue,
pronunciation, pauses and intonation. Run capabilities --language ru --json
or speak --help before submitting.

Agent quickstart: https://www.ttsbuddy.com/docs/developers/agent-quickstart
Typical first run: doctor --json, authenticate with auth email start/verify or
auth browser, choose a voice with voices --json, then speak --json or
speak --output audio.mp3 --json. Resume a known job with status <job_id> or
download <job_id>; email verification requires an authorized mailbox owner.`,

	SilenceUsage:  true,
	SilenceErrors: true,

	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		configDirOverrideErr = nil
		if commandUsesTTSSubmission(cmd) {
			resolved, err := resolveExecutionContext(flagExecutionContext, os.Getenv("TTSBUDDY_EXECUTION_CONTEXT"), cmd.Flags().Changed("execution-context"))
			if err != nil {
				return cliError(2, err.Error(), "INVALID_EXECUTION_CONTEXT", "Set --execution-context or TTSBUDDY_EXECUTION_CONTEXT to unknown, human, agent, or automation.", false)
			}
			resolvedExecutionContext = resolved
		} else {
			resolvedExecutionContext = "unknown"
		}
		err := config.SetConfigDirOverride(flagConfigDir)
		if cmd.Flags().Changed("config-dir") && strings.TrimSpace(flagConfigDir) == "" {
			err = fmt.Errorf("--config-dir requires an absolute path")
		}
		if err != nil {
			if cmd.Name() != "doctor" {
				return err
			}
			_ = config.SetConfigDirOverride("")
			configDirOverrideErr = err
			return nil
		}

		name := cmd.Name()
		if name == "version" || name == "help" || name == "voices" || name == "capabilities" || name == "doctor" || isCompletionCommand(cmd) {
			resolvedCfg = nil // clear stale state
			return nil
		}

		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}

		var warnings []string
		resolvedCfg, warnings = config.Resolve(cfg, credentialFlags(cmd))

		if !flagJSON {
			for _, w := range warnings {
				fmt.Fprintln(os.Stderr, "Warning:", w)
			}
		}

		if resolvedCfg.APIKey != "" && commandUsesCredentialedAPI(cmd) {
			return config.CheckCredentialedAPIURL(resolvedCfg.APIURL, resolvedCfg.AllowCustomAPIURL)
		}
		return nil
	},
}

func credentialFlags(cmd *cobra.Command) config.FlagValues {
	if cmd.Flags().Changed("key") {
		return config.FlagValues{APIKey: &flagAPIKey}
	}
	return config.FlagValues{}
}

func commandUsesCredentialedAPI(cmd *cobra.Command) bool {
	switch cmd.CommandPath() {
	case "ttsbuddy status", "ttsbuddy download", "ttsbuddy billing plans", "ttsbuddy billing status",
		"ttsbuddy billing quote", "ttsbuddy billing upgrade":
		return true
	}
	return commandUsesTTSSubmission(cmd)
}

func commandUsesTTSSubmission(cmd *cobra.Command) bool {
	path := cmd.CommandPath()
	return path == "ttsbuddy speak" || path == "ttsbuddy web"
}

func init() {
	info, ok := debug.ReadBuildInfo()
	Version, Commit, Date = resolveBuildMetadata(Version, Commit, Date, info, ok)

	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.SetFlagErrorFunc(showHelpForUsageError)
	flags := rootCmd.PersistentFlags()
	flags.StringVarP(&flagAPIKey, "key", "k", "", "API key (overrides config/env)")
	flags.StringVar(&flagConfigDir, "config-dir", "", "config/session directory (absolute path; env: TTSBUDDY_CONFIG_DIR)")
	flags.BoolVar(&flagJSON, "json", false, "JSON output to stdout only")
	flags.BoolVar(&flagQuiet, "quiet", false, "suppress progress output")
	flags.StringVar(&flagExecutionContext, "execution-context", "", "declared execution context for synthesis (unknown, human, agent, automation; env: TTSBUDDY_EXECUTION_CONTEXT)")

	rootCmd.SetVersionTemplate(versionString() + "\n")
	rootCmd.Version = Version
}

func Execute() error {
	err := rootCmd.Execute()
	if err == nil {
		return nil
	}

	help, shown := err.(*helpShownError)
	failure, structured := err.(*exitError)
	if shown {
		failure = plainExit(help.code, help.msg)
	} else if !structured {
		failure = plainExit(1, err.Error())
	}
	if flagJSON {
		payload := failure.jsonPayload
		if payload == nil {
			payload = structuredErrorPayload(failure)
		}
		data, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Println(string(data))
	} else if !shown {
		fmt.Fprintln(os.Stderr, "Error:", failure.msg)
		if failure.idempotencyKey != "" && strings.Contains(failure.nextAction, "<same-value>") {
			fmt.Fprintln(os.Stderr, "Recovery:", strings.ReplaceAll(failure.nextAction, "<same-value>", failure.idempotencyKey))
		}
	}
	os.Exit(failure.code)
	return nil
}

func writeCompactJSON(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }
