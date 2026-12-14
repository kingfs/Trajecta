package main

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/kingfs/Trajecta/internal/legacymigrate"
)

func newSQLiteCommand(runtime *cliRuntime) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sqlite",
		Short: "Inspect the legacy SQLite application databases",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newSQLiteListCommand(runtime))
	return cmd
}

func newSQLiteListCommand(runtime *cliRuntime) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the legacy SQLite databases that would be migrated",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, cfg, err := runtime.prepare()
			if err != nil {
				return err
			}
			paths, warnings, err := runtime.resolveSQLitePaths(cfg)
			if err != nil {
				return err
			}
			candidates := make([]legacymigrate.SQLiteCandidate, 0, len(paths))
			for _, path := range paths {
				info, statErr := os.Stat(path)
				if statErr != nil {
					continue
				}
				candidates = append(candidates, legacymigrate.SQLiteCandidate{
					Path: path, Size: info.Size(), ModTime: info.ModTime(),
				})
			}
			return runtime.writeResult(cmd.OutOrStdout(), "sqlite list", true, map[string]any{
				"databases": candidates,
			}, func(w io.Writer) error {
				if len(candidates) == 0 {
					fmt.Fprintln(w, "no legacy SQLite application database was found")
				}
				for _, candidate := range candidates {
					fmt.Fprintf(w, "  %-60s %10s  %s\n", candidate.Path, humanBytes(candidate.Size), candidate.ModTime.Format("2006-01-02 15:04"))
				}
				return nil
			}, warnings)
		},
	}
}
