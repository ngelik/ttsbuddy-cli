package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var completionNoDesc bool

var completionCmd = &cobra.Command{
	Use:   "completion",
	Short: "Generate the autocompletion script for the specified shell",
	Long: `Generate the autocompletion script for ttsbuddy for the specified shell.
See each sub-command's help for details on how to use the generated script.`,
	Args: noArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(os.Stdout)
		return cmd.Help()
	},
}

var (
	completionBashCmd       = shellCompletion("bash")
	completionZshCmd        = shellCompletion("zsh")
	completionFishCmd       = shellCompletion("fish")
	completionPowerShellCmd = shellCompletion("powershell")
)

func shellCompletion(shell string) *cobra.Command {
	short := "Generate the autocompletion script for "
	intro := short + "the " + shell + " shell."
	if shell == "powershell" {
		intro = short + shell + "."
	}
	c := &cobra.Command{
		Use: shell, Short: short + shell, Long: completionLong(shell, intro),
		Args: noArgs, DisableFlagsInUseLine: shell == "bash",
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := cmd.Root()
			switch shell {
			case "bash":
				return root.GenBashCompletionV2(os.Stdout, !completionNoDesc)
			case "fish":
				return root.GenFishCompletion(os.Stdout, !completionNoDesc)
			case "zsh":
				if completionNoDesc {
					return root.GenZshCompletionNoDesc(os.Stdout)
				}
				return root.GenZshCompletion(os.Stdout)
			case "powershell":
				if completionNoDesc {
					return root.GenPowerShellCompletion(os.Stdout)
				}
				return root.GenPowerShellCompletionWithDesc(os.Stdout)
			}
			return fmt.Errorf("unknown completion shell %q", shell)
		},
	}
	c.Flags().BoolVar(&completionNoDesc, "no-descriptions", false, "disable completion descriptions")
	return c
}

func init() {
	completionCmd.AddCommand(completionBashCmd, completionZshCmd, completionFishCmd, completionPowerShellCmd)
	rootCmd.AddCommand(completionCmd)
}

func completionLong(shell, intro string) string {
	return fmt.Sprintf(`%s

Print the completion script to stdout:

	ttsbuddy completion %s

Redirect or source that output according to your %s setup.`, intro, shell, shell)
}

func isCompletionCommand(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "completion" {
			return true
		}
	}
	return false
}
