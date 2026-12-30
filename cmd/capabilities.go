package cmd

import (
	"fmt"
	"strings"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/display"
	"github.com/spf13/cobra"
)

type capabilityRow struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Language     string              `json:"language_code"`
	Locale       string              `json:"locale_code"`
	Default      bool                `json:"is_default,omitempty"`
	Availability string              `json:"availability"`
	Controls     *api.SpeechControls `json:"speech_controls,omitempty"`
}

func init() {
	cmd := &cobra.Command{
		Use: "capabilities", Short: "Discover account speech controls without signing in",
		Long: "Check live English and Russian voice support for automatic narration, pronunciation, pauses and intonation. Without filters, show only voices advertising controls.",
		Args: noArgs, RunE: runCapabilities,
	}
	cmd.Flags().String("language", "", "language or locale, e.g. en, en-gb, ru")
	cmd.Flags().String("voice", "", "voice ID from ttsbuddy voices")
	rootCmd.AddCommand(cmd)
}

func runCapabilities(cmd *cobra.Command, _ []string) error {
	language, _ := cmd.Flags().GetString("language")
	voice, _ := cmd.Flags().GetString("voice")
	catalog, err := publicCatalog(cmd)
	if err != nil {
		return err
	}
	id := catalog.PublicSelection(voice)
	rows := []capabilityRow{}
	for _, v := range api.FilterVoices(catalog.Voices, language, "") {
		if voice != "" && v.ID != id {
			continue
		}
		state := "advertised"
		if v.SpeechControls == nil {
			if voice == "" && language == "" {
				continue
			}
			state = "unsupported"
			if catalog.Revision == "" || v.LanguageCode == "en" || v.LanguageCode == "ru" {
				state = "unconfirmed"
			}
		}
		rows = append(rows, capabilityRow{v.ID, v.Name, v.LanguageCode, v.LocaleCode, v.IsDefault, state, v.SpeechControls})
	}
	if len(rows) == 0 && voice != "" {
		return unavailableVoiceError()
	}
	if flagJSON {
		return display.PrintJSON(struct {
			Revision string          `json:"catalog_revision,omitempty"`
			Guide    string          `json:"documentation"`
			Voices   []capabilityRow `json:"voices"`
		}{catalog.Revision, api.SpeechGuide, rows})
	}
	fmt.Println("Speech controls for direct account text")
	if len(rows) == 0 {
		fmt.Println("No matching voices advertise speech controls.")
	}
	for _, r := range rows {
		if c := r.Controls; c != nil {
			fmt.Printf("%s (%s)  delivery [%s]  edits [%s]  formats [%s]\n", r.ID, r.Locale, strings.Join(c.Delivery, ", "), strings.Join(c.SpeechEdits, ", "), strings.Join(c.InputFormats, ", "))
		} else {
			fmt.Println(r.ID, r.Availability)
		}
	}
	fmt.Println(api.SpeechGuide)
	return nil
}
