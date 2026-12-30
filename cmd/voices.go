package cmd

import (
	"cmp"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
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
return one deterministic voice within those filters.
Use --json for speech_controls or run ttsbuddy capabilities --language en.`,
	Args: noArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var voices []api.Voice
		var catalog *api.HostedCatalog

		if voicesOffline {
			voices = api.CuratedVoices()
		} else {
			var err error
			catalog, err = publicCatalog(cmd)
			if err != nil {
				return err
			}
			voices = catalog.Voices
		}

		voices = api.FilterVoices(voices, voicesLanguage, voicesEngine)
		api.SortVoices(voices)
		if voicesRecommended {
			recommended, ok := api.RecommendedVoice(voices)
			if catalog != nil && len(voices) > 0 && voicesLanguage != "" {
				recommended, ok = catalog.DefaultForLanguage(voicesLanguage)
			}
			if ok {
				voices = []api.Voice{recommended}
			}
		}
		if len(voices) == 0 && (voicesLanguage != "" || voicesEngine != "") {
			stderrMsg("No voices matched the requested filters\n")
		}

		if flagJSON {
			return display.PrintJSON(voices)
		}

		// Table output
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "ID\tNAME\tGENDER\tLANGUAGE\tCODE\tENGINE")
		_, _ = fmt.Fprintln(w, "──\t────\t──────\t────────\t────\t──────")

		for _, v := range voices {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
				v.ID, cmp.Or(v.Name, "-"), v.Gender, v.Language, v.LanguageCode, cmp.Or(v.Engine, "-"))
		}
		return w.Flush()
	},
}

func init() {
	flags := voicesCmd.Flags()
	flags.BoolVar(&voicesAll, "all", false, "fetch full live voice catalog")
	flags.BoolVar(&voicesOffline, "offline", false, "list the bundled catalog without checking availability")
	voicesCmd.MarkFlagsMutuallyExclusive("offline", "all")
	flags.StringVar(&voicesLanguage, "language", "", "filter by language code")
	flags.StringVar(&voicesEngine, "engine", "", "filter by voice engine")
	flags.BoolVar(&voicesRecommended, "recommended", false, "return one deterministic recommended voice")
	rootCmd.AddCommand(voicesCmd)
}

func publicCatalog(cmd *cobra.Command) (*api.HostedCatalog, error) {
	base := os.Getenv("TTSBUDDY_TTS_API_BASE_URL")
	if base == "" {
		if cfg, err := config.Load(); err == nil {
			base = cfg.TTSAPIBaseURL
		}
	}
	stderrMsg("Fetching voice catalog...\n")

	catalog, err := liveCatalog(cmd.Context(), cmp.Or(base, config.DefaultTTSAPIBaseURL))
	if err != nil {
		return nil, cliError(1, "live voice catalog unavailable or incomplete",
			"CATALOG_UNAVAILABLE", "Retry live discovery or use ttsbuddy voices --offline for the bundled offline inventory.", true)
	}
	return catalog, nil
}
