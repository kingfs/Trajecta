package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/store"
)

// The 30-day zero-call gate for removing a deprecated endpoint (Task 0.25)
// reads the usage_counter rows the proxy/Monitor already flush into
// system_events. This command is only a reader: it never writes or deletes.
type usageCountRow struct {
	Pattern string `json:"pattern"`
	Day     string `json:"day"`
	Count   int    `json:"count"`
}

func newUsageCommand(runtime *Runtime) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "usage",
		Short:         "Inspect deprecated-endpoint usage counters",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RequireSubcommand(cmd)
		},
	}
	cmd.AddCommand(newUsageCountsCommand(runtime))
	return cmd
}

func newUsageCountsCommand(runtime *Runtime) *cobra.Command {
	var since string
	var days int
	cmd := &cobra.Command{
		Use:   "counts",
		Short: "Sum usage_counter rows per pattern over a window (default 30 days)",
		Long: `Reads the usage_counter rows under system_events and sums them per pattern
and day. Use it before deleting a deprecated endpoint: a pattern with a zero
sum over 30 days is eligible under the removal gate; anything else needs
another release.

Example: trajecta usage counts --days 30 --format json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(runtime.ConfigPath())
			if err != nil {
				return err
			}
			st, err := appdb.Open(cfg)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()

			cutoff := time.Now().UTC().AddDate(0, 0, -days)
			if strings.TrimSpace(since) != "" {
				parsed, parseErr := time.Parse(time.RFC3339, since)
				if parseErr != nil {
					return UsageError(fmt.Sprintf("--since %q is not an RFC3339 timestamp", since), "since")
				}
				cutoff = parsed.UTC()
			}
			rows, totals, err := usageCountsSince(context.Background(), st, cutoff)
			if err != nil {
				return err
			}
			report := map[string]any{
				"since":  cutoff.Format(time.RFC3339),
				"days":   days,
				"rows":   rows,
				"totals": totals,
			}
			return WriteResultWithState(cmd.OutOrStdout(), runtime.OutputFormat(), "usage.counts", true, report, nil, func(w io.Writer) error {
				patterns := make([]string, 0, len(totals))
				for pattern := range totals {
					patterns = append(patterns, pattern)
				}
				sort.Strings(patterns)
				for _, pattern := range patterns {
					fmt.Fprintf(w, "%s\t%d\n", pattern, totals[pattern])
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "RFC3339 start of the window (default: now minus --days)")
	cmd.Flags().IntVar(&days, "days", 30, "window length in days when --since is not set")
	return cmd
}

// usageCountsSince reads every flushed usage row in the window. It is a plain
// system_events read; the category/source pair is the same one the flusher
// writes (usagecounter.Flush).
func usageCountsSince(ctx context.Context, st *store.Store, cutoff time.Time) ([]usageCountRow, map[string]int, error) {
	rows := make([]usageCountRow, 0, 64)
	totals := map[string]int{}
	for page := 1; ; page++ {
		result, err := st.ListSystemEvents(store.SystemEventFilter{
			Category: "usage",
			Source:   "usage_counter",
			Since:    cutoff,
			Page:     page,
			PageSize: 500,
		})
		if err != nil {
			return nil, nil, err
		}
		if len(result.Items) == 0 {
			break
		}
		for _, event := range result.Items {
			var details struct {
				Pattern string `json:"pattern"`
				Day     string `json:"day"`
				Count   int    `json:"count"`
			}
			if err := json.Unmarshal(event.DetailsJSON, &details); err != nil || details.Pattern == "" {
				continue
			}
			if details.Day < cutoff.UTC().Format("2006-01-02") {
				continue
			}
			rows = append(rows, usageCountRow{Pattern: details.Pattern, Day: details.Day, Count: details.Count})
			totals[details.Pattern] += details.Count
		}
		if len(result.Items) < 500 {
			break
		}
	}
	return rows, totals, nil
}
