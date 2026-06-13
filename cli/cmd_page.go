package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) pageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "page <title>",
		Short: "Show a Wikiversity page",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a.progressf("fetching page %q...", args[0])
			res, err := a.client.Page(cmd.Context(), args[0])
			if err != nil {
				return codeError(exitError, err)
			}
			return a.render(res)
		},
	}
	return cmd
}
