package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/providerprobe"
	"github.com/spf13/cobra"
)

type providerProbeOptions struct {
	configPath string
	format     string
	stdout     io.Writer
	id         string
	timeout    time.Duration
	command    string
}

func newProviderCommand(runtime *Runtime) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "provider",
		Short:         "Inspect configured upstream providers",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RequireSubcommand(cmd)
		},
	}
	cmd.AddCommand(newProviderProbeCommand(runtime))
	cmd.AddCommand(newProviderProbeReportCommand(runtime))
	cmd.AddCommand(newProviderProbeApplyCommand(runtime))
	return cmd
}

func newProviderProbeCommand(runtime *Runtime) *cobra.Command {
	var id string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "probe",
		Short: "Probe configured upstream provider API surfaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RunCode(func() int {
				return runProviderProbeWithOptions(providerProbeOptions{
					configPath: runtime.ConfigPath(),
					format:     runtime.OutputFormat(),
					stdout:     cmd.OutOrStdout(),
					id:         id,
					timeout:    timeout,
					command:    "provider.probe",
				})
			})
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Probe only the upstream target with this id")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "HTTP timeout for each probe request")
	return cmd
}

func newProviderProbeApplyCommand(runtime *Runtime) *cobra.Command {
	var id string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "probe-apply",
		Short: "Apply provider probe suggestions to managed channels",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RunCode(func() int {
				return runProviderProbeApplyWithOptions(providerProbeOptions{
					configPath: runtime.ConfigPath(),
					format:     runtime.OutputFormat(),
					stdout:     cmd.OutOrStdout(),
					id:         id,
					timeout:    timeout,
					command:    "provider.probe_apply",
				})
			})
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Apply suggestions only to the channel with this id")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "HTTP timeout for each probe request")
	return cmd
}

func newProviderProbeReportCommand(runtime *Runtime) *cobra.Command {
	var id string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "probe-report",
		Short: "Generate a read-only batch provider probe report for configured upstreams",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RunCode(func() int {
				return runProviderProbeWithOptions(providerProbeOptions{
					configPath: runtime.ConfigPath(),
					format:     runtime.OutputFormat(),
					stdout:     cmd.OutOrStdout(),
					id:         id,
					timeout:    timeout,
					command:    "provider.probe_report",
				})
			})
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Report only the upstream target with this id")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "HTTP timeout for each probe request")
	return cmd
}

func runProviderProbeWithOptions(opts providerProbeOptions) int {
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", opts.configPath, "error", err)
		return 1
	}
	timeout := opts.timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	client := httpx.NewClient(httpx.ClientOptions{Timeout: timeout, UserAgent: "trajecta-cli"}).HTTP()
	ctx := context.Background()
	st, err := appdb.Open(cfg)
	if err != nil {
		slog.Error("Open application store failed", "error", err)
		return 1
	}
	defer func() {
		if err := st.Close(); err != nil {
			slog.Error("Close application store failed", "error", err)
		}
	}()
	svc := channel.NewService(st).WithHTTPClient(client)
	result, err := svc.ProviderProbeReport(ctx, channel.ProviderProbeReportOptions{ChannelID: strings.TrimSpace(opts.id)})
	if err != nil {
		slog.Error("Provider probe target selection failed", "error", err)
		return 2
	}
	for _, report := range result.Reports {
		if report.Status == providerprobe.StatusError && report.Error != "" {
			slog.Error("Provider probe failed", "provider_id", report.ProviderID, "error", report.Error)
		}
	}
	command := strings.TrimSpace(opts.command)
	if command == "" {
		command = "provider.probe"
	}
	if err := WriteResult(stdoutOrDefault(opts.stdout), opts.format, command, result, func(w io.Writer) error {
		writeProviderProbeText(w, result)
		return nil
	}); err != nil {
		slog.Error("Write provider probe result failed", "error", err)
		return 1
	}
	return 0
}

func runProviderProbeApplyWithOptions(opts providerProbeOptions) int {
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", opts.configPath, "error", err)
		return 1
	}
	st, err := appdb.Open(cfg)
	if err != nil {
		slog.Error("Open application store failed", "error", err)
		return 1
	}
	defer func() {
		if err := st.Close(); err != nil {
			slog.Error("Close application store failed", "error", err)
		}
	}()

	timeout := opts.timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	svc := channel.NewService(st).WithHTTPClient(httpx.NewClient(httpx.ClientOptions{Timeout: timeout, UserAgent: "trajecta-cli"}).HTTP())
	result, err := svc.ApplyProviderProbeReport(context.Background(), channel.ProviderProbeReportOptions{
		ChannelID: strings.TrimSpace(opts.id),
	})
	auditTarget := strings.TrimSpace(opts.id)
	if auditTarget == "" {
		auditTarget = "all"
	}
	if err != nil {
		_ = auditCLIFailure(context.Background(), st, opaudit.ActionProviderProbeApply, "channel", auditTarget, "", "probe_apply_failed", nil)
		slog.Error("Provider probe apply failed", "error", err)
		return 2
	}
	appliedCount := 0
	for _, item := range result.Applied {
		if item.Applied {
			appliedCount++
		}
	}
	skippedCount := len(result.Applied) - appliedCount
	auditWarning := auditCLISuccess(context.Background(), st, opaudit.ActionProviderProbeApply, "channel", auditTarget, "", map[string]any{
		"applied_count": appliedCount,
		"skipped_count": skippedCount,
	})
	command := strings.TrimSpace(opts.command)
	if command == "" {
		command = "provider.probe_apply"
	}
	warnings := ResultWarnings(result)
	if auditWarning != "" {
		warnings = append(warnings, auditWarning)
	}
	if err := WriteResultWithWarnings(stdoutOrDefault(opts.stdout), opts.format, command, result, warnings, func(w io.Writer) error {
		writeProviderProbeApplyText(w, result)
		return nil
	}); err != nil {
		slog.Error("Write provider probe apply result failed", "error", err)
		return 1
	}
	return 0
}

func writeProviderProbeText(w io.Writer, result providerprobe.BatchReport) {
	for _, report := range result.Reports {
		id := report.ProviderID
		if id == "" {
			id = "default"
		}
		if report.TargetSource != "" {
			fmt.Fprintf(w, "source: %s\n", report.TargetSource)
		}
		fmt.Fprintf(w, "provider: %s\n", id)
		fmt.Fprintf(w, "base_url: %s\n", report.BaseURL)
		fmt.Fprintf(w, "status: %s\n", report.Status)
		if report.SuggestedProtocolFamily != "" {
			fmt.Fprintf(w, "suggested_protocol_family: %s\n", report.SuggestedProtocolFamily)
		}
		if report.SuggestedAPIType != "" {
			fmt.Fprintf(w, "suggested_api_type: %s\n", report.SuggestedAPIType)
		}
		if len(report.Capabilities) > 0 {
			fmt.Fprintf(w, "capabilities: %s\n", strings.Join(report.Capabilities, ","))
		}
		if len(report.Warnings) > 0 {
			fmt.Fprintf(w, "warnings: %s\n", strings.Join(report.Warnings, "; "))
		}
		fmt.Fprintln(w)
	}
}

func writeProviderProbeApplyText(w io.Writer, result channel.ProviderProbeApplyResult) {
	fmt.Fprintln(w, "provider probe report")
	writeProviderProbeText(w, result.Report)
	if len(result.Applied) == 0 {
		fmt.Fprintln(w, "applied: none")
		return
	}
	fmt.Fprintln(w, "channel apply results")
	for _, item := range result.Applied {
		channelID := item.ChannelID
		if channelID == "" {
			channelID = "default"
		}
		fmt.Fprintf(w, "channel: %s\n", channelID)
		fmt.Fprintf(w, "status: %s\n", item.Status)
		fmt.Fprintf(w, "applied: %t\n", item.Applied)
		if len(item.AppliedFields) > 0 {
			fmt.Fprintf(w, "applied_fields: %s\n", strings.Join(item.AppliedFields, ","))
		}
		if item.SkippedReason != "" {
			fmt.Fprintf(w, "skipped_reason: %s\n", item.SkippedReason)
		}
		fmt.Fprintln(w)
	}
}
