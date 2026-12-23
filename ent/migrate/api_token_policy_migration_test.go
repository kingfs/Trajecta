package entmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4/source/iofs"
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

// The policy migration shares the version namespace with the operation-audit
// migration from the sibling branch. Pin one version for both dialects and load
// each directory through the same iofs driver the application migrator uses:
// golang-migrate keys sources by version, so a shared timestamp fails only at
// startup after the merge.
func TestAPITokenPolicyMigrationVersionIsUniqueAndLoadable(t *testing.T) {
	for _, dir := range []string{filepath.Join("..", "migrations"), filepath.Join("..", "postgres-migrations")} {
		matches, err := filepath.Glob(filepath.Join(dir, "*_add_api_token_policy.up.sql"))
		if err != nil {
			t.Fatalf("glob %s add_api_token_policy: %v", dir, err)
		}
		if len(matches) != 1 {
			t.Fatalf("%s add_api_token_policy up migrations = %v, want exactly one", dir, matches)
		}
		const wantVersion = "20261223121000"
		base := filepath.Base(matches[0])
		if version := strings.SplitN(base, "_", 2)[0]; version != wantVersion {
			t.Fatalf("%s policy migration version = %q, want %q (unique against B2-7's 20261223120000_add_operation_audit_logs)", dir, version, wantVersion)
		}
		driver, err := iofs.New(os.DirFS(dir), ".")
		if err != nil {
			t.Fatalf("iofs.New(%s) failed (duplicate migration version?): %v", dir, err)
		}
		if err := driver.Close(); err != nil {
			t.Fatalf("iofs driver Close(%s) error = %v", dir, err)
		}
	}
}
