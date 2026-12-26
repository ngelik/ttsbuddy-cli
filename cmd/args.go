package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func newCommand(use, help string, args cobra.PositionalArgs, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{Use: use, Short: help, Args: args, RunE: run}
}

func plainExit(code int, message string) *exitError {
	return &exitError{code: code, msg: message}
}

type helpShownError struct {
	*exitError
}

func exactArgs(n int) cobra.PositionalArgs {
	return helpOnArgError(cobra.ExactArgs(n))
}

func maxArgs(n int) cobra.PositionalArgs {
	return helpOnArgError(cobra.MaximumNArgs(n))
}

var noArgs = helpOnArgError(cobra.NoArgs)

func helpOnArgError(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return showHelpForUsageError(cmd, err)
		}
		return nil
	}
}

func showHelpForUsageError(cmd *cobra.Command, err error) error {
	wrapped := plainExit(2, err.Error())
	if flagJSON {
		return wrapped
	}
	cmd.SetOut(os.Stderr)
	if helpErr := cmd.Help(); helpErr != nil {
		return plainExit(2, fmt.Sprintf("%s; additionally failed to show help: %v", err, helpErr))
	}
	return &helpShownError{exitError: wrapped}
}
