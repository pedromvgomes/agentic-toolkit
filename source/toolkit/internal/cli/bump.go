package cli

import "github.com/spf13/cobra"

func newBumpCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bump",
		Short: "Find the pins that have a newer eligible version",
		// Without a RunE, cobra takes an unknown subcommand as an argument,
		// prints help and exits 0.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newBumpCheckCmd(env))
	return cmd
}
