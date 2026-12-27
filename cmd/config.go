package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/spf13/cobra"
)

const validConfigKeysMessage = "Valid keys: key, api_key, voice, language, default_language, speed, timeout, output_dir, api_url, cli_auth_url, tts_api_base_url, allow_custom_api_url"

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Show or set configuration",
	Long: `Show all configuration values, or get/set individual values.

Usage:
  ttsbuddy config                    Show all config values
  ttsbuddy config get <key>          Show a single value
  ttsbuddy config set <key> <value>  Set a value

` + validConfigKeysMessage,
	Args: noArgs,
	RunE: showConfig,
}

func showConfig(_ *cobra.Command, args []string) error {
	cfg := resolvedCfg
	switch {
	case len(args) > 0 && !config.IsValidKey(args[0]):
		return unknownConfigKey(args[0])
	case cfg == nil:
		return plainExit(1, "config not loaded")
	case len(args) > 0:
		fmt.Println(getResolvedValue(cfg, args[0]))
	case flagJSON:
		out := *cfg
		out.APIKey, out.Voice = config.RedactKey(cfg.APIKey), api.PublicVoiceID(cfg.Voice)
		return display.PrintJSON(out)
	default:
		for _, key := range []string{"key", "voice", "language", "speed", "timeout", "output_dir", "api_url", "cli_auth_url", "tts_api_base_url", "allow_custom_api_url"} {
			fmt.Printf("%-20s %s\n", key+":", getResolvedValue(cfg, key))
		}
	}
	return nil
}

func unknownConfigKey(key string) error {
	return plainExit(2, fmt.Sprintf("unknown config key: %s\n%s", key, validConfigKeysMessage))
}

var configGetCmd = newCommand("get <key>", "Show a config value", exactArgs(1), showConfig)

var configSetCmd = newCommand("set <key> <value>", "Set a config value", exactArgs(2), func(cmd *cobra.Command, args []string) error {
	key, value := args[0], args[1]

	if !config.IsValidKey(key) {
		return unknownConfigKey(key)
	}

	label, shown := key, value
	switch key {
	case "key", "api_key":
		if !config.IsExternalCredential(value) {
			return plainExit(2, config.InvalidCredentialMessage)
		}
		label, shown = "API key", config.RedactKey(value)

	case "voice":
		if config.IsRetiredRussianVoice(value, resolvedCfg.Language) {
			return retiredRussianVoiceError()
		}
		// A live response supersedes the bundled set even for familiar IDs.
		// An offline save of a known public ID never authorizes a submission.
		publicID := api.CanonicalVoiceID(value)
		catalog, lookupErr := liveCatalog(cmd.Context(), resolvedCfg.TTSAPIBaseURL)
		if lookupErr == nil {
			publicID = catalogPublicVoiceID(catalog, value)
		} else if publicID == "" || !strings.EqualFold(strings.TrimSpace(value), publicID) {
			return cliError(1, "could not verify the selected voice against the live catalog", "CATALOG_UNAVAILABLE", "Retry ttsbuddy voices --all or set a public voice ID.", true)
		}
		value, shown = publicID, api.PublicVoiceID(publicID)
		if value == "" {
			return plainExit(2, "unknown voice; select a voice ID from ttsbuddy voices")
		}
	}
	if err := config.Set(key, value); err != nil {
		code := 1 // runtime/IO error
		if _, ok := err.(*config.ValidationError); ok {
			code = 2 // user input error
		}
		return plainExit(code, "setting config: "+err.Error())
	}

	fmt.Fprintf(os.Stderr, "%s set: %s\n", label, shown)
	return nil
})

func getResolvedValue(r *config.ResolvedConfig, key string) string {
	switch key {
	case "key", "api_key":
		return config.RedactKey(r.APIKey)
	case "voice":
		return api.PublicVoiceID(r.Voice)
	case "language", "default_language":
		return r.Language
	case "speed":
		return config.FormatSpeed(r.Speed)
	case "timeout":
		return r.PollTimeout
	case "output_dir":
		return r.OutputDir
	case "api_url":
		return r.APIURL
	case "cli_auth_url":
		return r.CLIAuthURL
	case "tts_api_base_url":
		return r.TTSAPIBaseURL
	case "allow_custom_api_url":
		return fmt.Sprintf("%t", r.AllowCustomAPIURL)
	default:
		return ""
	}
}

func init() {
	configCmd.AddCommand(configGetCmd, configSetCmd)
	rootCmd.AddCommand(configCmd)
}
