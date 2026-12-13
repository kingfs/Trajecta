package cli

import (
	"time"

	"github.com/spf13/cobra"
)

// newChannelCommand is the additive CLI grouping from Task 3.44. It does not
// replace `provider`: the old name and its flags/envelope stay exactly as they
// were, and this group exposes the same probe under the channel vocabulary.
func newChannelCommand(runtime *Runtime) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "channel",
		Short:         "Channel probe entry points (alias of provider probe)",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RequireSubcommand(cmd)
		},
	}
	cmd.AddCommand(newChannelProbeCommand(runtime))
	return cmd
}

func newChannelProbeCommand(runtime *Runtime) *cobra.Command {
	var id string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "probe",
		Short: "Probe configured channels' upstream API surfaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RunCode(func() int {
				return runProviderProbeWithOptions(providerProbeOptions{
					configPath: runtime.ConfigPath(),
					format:     runtime.OutputFormat(),
					stdout:     cmd.OutOrStdout(),
					id:         id,
					timeout:    timeout,
					command:    "channel.probe",
				})
			})
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Probe only this channel id")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "HTTP timeout for each probe request")
	return cmd
}
