package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) suggestCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suggest <prefix>",
		Short: "Autocomplete Wikiversity page titles",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n := a.effectiveLimit(10)
			a.progressf("suggesting for %q...", args[0])
			results, err := a.client.Suggest(cmd.Context(), args[0], n)
			if err != nil {
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(results, len(results))
		},
	}
	return cmd
}
