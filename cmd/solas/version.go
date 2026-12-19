package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
)

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		GroupID: groupOther,
		Short:   "Print version information",
		Args:    cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "solas %s\n", app.ResolvedVersion())
		},
	}
}
