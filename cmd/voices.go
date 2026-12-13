package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/spf13/cobra"
)

var (
	voicesAll         bool
	voicesOffline     bool
	voicesLanguage    string
	voicesEngine      string
	voicesRecommended bool
)

var voicesCmd = &cobra.Command{
	Use:   "voices",
	Short: "List available TTS voices",
	Long: `List available TTS voices.

By default, fetches the currently deployed catalog. Use --offline for the
bundled voice inventory when disconnected. --all also requests the live catalog.

Use --language and --engine to filter the catalog. Use --recommended to
return one deterministic voice within those filters.`,
	Args: noArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var voices []api.Voice

		if !voicesOffline {
			// Resolve TTS API base URL: env > config file > default.
			// Config loading is best-effort — broken HOME won't block voices.
			client := api.NewClient("", "", Version)
			ttsBaseURL := os.Getenv("TTSBUDDY_TTS_API_BASE_URL")
			if ttsBaseURL == "" {
				if cfg, err := config.Load(); err == nil && cfg.TTSAPIBaseURL != "" {
					ttsBaseURL = cfg.TTSAPIBaseURL
				} else {
					ttsBaseURL = config.DefaultTTSAPIBaseURL
				}
			}

			stderrMsg("Fetching voice catalog...\n")
			catalog, err := client.FetchHostedCatalog(cmd.Context(), ttsBaseURL)
			if err != nil {
				return structuredExitError(1, "live voice catalog unavailable or incomplete", "CLI_ERROR", "CATALOG_UNAVAILABLE", "Retry live discovery or use ttsbuddy voices --offline for the bundled offline inventory.", true, 0)
			}
			voices = catalog.Voices
		} else {
			voices = api.CuratedVoices()
		}

		voices = api.FilterVoices(voices, voicesLanguage, voicesEngine)
		api.SortVoices(voices)
		if voicesRecommended {
			if recommended, ok := api.RecommendedVoice(voices); ok {
				voices = []api.Voice{recommended}
			}
		}
		if len(voices) == 0 && (voicesLanguage != "" || voicesEngine != "") {
			stderrMsg("No voices matched the requested filters\n")
		}

		if flagJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(voices)
		}

		// Table output
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "ID\tNAME\tGENDER\tLANGUAGE\tCODE\tENGINE")
		_, _ = fmt.Fprintln(w, "──\t────\t──────\t────────\t────\t──────")

		for _, v := range voices {
			name := v.Name
			if name == "" {
				name = "-"
			}
			engine := v.Engine
			if engine == "" {
				engine = "-"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", v.ID, name, v.Gender, v.Language, v.LanguageCode, engine)
		}
		return w.Flush()
	},
}

func init() {
	voicesCmd.Flags().BoolVar(&voicesAll, "all", false, "fetch full live voice catalog")
	voicesCmd.Flags().BoolVar(&voicesOffline, "offline", false, "list the bundled catalog without checking availability")
	voicesCmd.MarkFlagsMutuallyExclusive("offline", "all")
	voicesCmd.Flags().StringVar(&voicesLanguage, "language", "", "filter by language code")
	voicesCmd.Flags().StringVar(&voicesEngine, "engine", "", "filter by voice engine")
	voicesCmd.Flags().BoolVar(&voicesRecommended, "recommended", false, "return one deterministic recommended voice")
	rootCmd.AddCommand(voicesCmd)
}
