package cli

import (
	"github.com/spf13/cobra"
)

func (a *App) listCmd() *cobra.Command {
	var category string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List pages in a Wikiversity category",
		RunE: func(cmd *cobra.Command, _ []string) error {
			n := a.effectiveLimit(20)
			a.progressf("listing category %q...", category)
			results, err := a.client.ListCategory(cmd.Context(), category, n)
			if err != nil {
				return codeError(exitError, err)
			}
			return a.renderOrEmpty(results, len(results))
		},
	}
	cmd.Flags().StringVar(&category, "category", "Computer_Science", "Wikiversity category name (without 'Category:' prefix)")
	return cmd
}
