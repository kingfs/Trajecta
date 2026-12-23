package entmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Both auth schema authorities must carry the token policy columns: Postgres
// applies checked-in SQL, and the SQLite auth database applies its embedded
// migration set. The down migrations must drop the same columns.
func TestAPITokenPolicyMigrationAddsColumnsInBothDialects(t *testing.T) {
	for _, dir := range []string{filepath.Join("..", "migrations"), filepath.Join("..", "postgres-migrations")} {
		upMatches, err := filepath.Glob(filepath.Join(dir, "*_add_api_token_policy.up.sql"))
		if err != nil {
			t.Fatalf("glob %s up migration: %v", dir, err)
		}
		if len(upMatches) != 1 {
			t.Fatalf("%s add_api_token_policy up migrations = %v, want exactly one", dir, upMatches)
		}
		up, err := os.ReadFile(upMatches[0])
		if err != nil {
			t.Fatalf("read %s: %v", upMatches[0], err)
		}
		for _, want := range []string{"api_tokens", "allowed_models", "rpm_limit"} {
			if !strings.Contains(string(up), want) {
				t.Fatalf("up migration %s missing %q", upMatches[0], want)
			}
		}

		downMatches, err := filepath.Glob(filepath.Join(dir, "*_add_api_token_policy.down.sql"))
		if err != nil {
			t.Fatalf("glob %s down migration: %v", dir, err)
		}
		if len(downMatches) != 1 {
			t.Fatalf("%s add_api_token_policy down migrations = %v, want exactly one", dir, downMatches)
		}
		down, err := os.ReadFile(downMatches[0])
		if err != nil {
			t.Fatalf("read %s: %v", downMatches[0], err)
		}
		for _, want := range []string{"api_tokens", "allowed_models", "rpm_limit"} {
			if !strings.Contains(string(down), want) {
				t.Fatalf("down migration %s missing %q", downMatches[0], want)
			}
		}
	}
}
