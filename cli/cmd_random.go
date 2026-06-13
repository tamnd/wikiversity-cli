package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) randomCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "random",
		Short: "Show random Wikiversity pages",
		RunE: func(cmd *cobra.Command, _ []string) error {
			n := a.effectiveLimit(5)
			a.progressf("fetching %d random pages...", n)
			results, err := a.client.Random(cmd.Context(), n)
			if err != nil {
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(results, len(results))
		},
	}
	return cmd
}
