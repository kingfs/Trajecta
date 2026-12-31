package entmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresDropRetiredSchemaMigration pins the safety properties of the
// migration that drops the remaining dead schema structures:
//
//   - the legacy projection tables and the dropped channel column are removed
//     unconditionally;
//   - parser_versions is only dropped after checking that it has no rows;
//   - the five eval tables are only dropped after checking that all five are
//     empty (or absent);
//   - the down migration recreates every removed table/column empty.
func TestPostgresDropRetiredSchemaMigration(t *testing.T) {
	ups, err := filepath.Glob(filepath.Join("..", "postgres-migrations", "*_drop_retired_schema.up.sql"))
	if err != nil {
		t.Fatalf("glob up migration: %v", err)
	}
	if len(ups) != 1 {
		t.Fatalf("drop_retired_schema up migrations = %v, want exactly one", ups)
	}
	downs, err := filepath.Glob(filepath.Join("..", "postgres-migrations", "*_drop_retired_schema.down.sql"))
	if err != nil {
		t.Fatalf("glob down migration: %v", err)
	}
	if len(downs) != 1 {
		t.Fatalf("drop_retired_schema down migrations = %v, want exactly one", downs)
	}

	upBytes, err := os.ReadFile(ups[0])
	if err != nil {
		t.Fatalf("read up migration: %v", err)
	}
	up := string(upBytes)

	ordered := []string{
		`DROP TABLE IF EXISTS "upstream_models"`,
		`DROP TABLE IF EXISTS "upstream_targets"`,
		`ALTER TABLE "channel_configs" DROP COLUMN IF EXISTS "allow_unknown_models"`,
		`IF to_regclass('parser_versions') IS NOT NULL THEN`,
		`IF parser_version_rows = 0 THEN`,
		`DROP TABLE "parser_versions"`,
		`FOREACH eval_table IN ARRAY ARRAY[`,
		`IF eval_total_rows = 0 THEN`,
	}
	last := -1
	for _, want := range ordered {
		idx := strings.Index(up, want)
		if idx < 0 {
			t.Fatalf("up migration missing %q", want)
		}
		if idx <= last {
			t.Fatalf("up migration %q is out of order", want)
		}
		last = idx
	}
	if !strings.Contains(up, `EXECUTE 'SELECT count(*) FROM "parser_versions"' INTO parser_version_rows`) {
		t.Fatal("parser_versions is dropped without counting its rows")
	}
	evalArrayStart := strings.Index(up, `FOREACH eval_table IN ARRAY ARRAY[`)
	evalArrayEnd := strings.Index(up[evalArrayStart:], `] LOOP`)
	if evalArrayStart < 0 || evalArrayEnd < 0 {
		t.Fatal("eval table list is not guarded by a FOREACH loop")
	}
	evalArray := up[evalArrayStart : evalArrayStart+evalArrayEnd]
	evalTables := []string{"datasets", "dataset_examples", "eval_runs", "experiment_runs", "scores"}
	for _, table := range evalTables {
		if !strings.Contains(evalArray, "'"+table+"'") {
			t.Fatalf("eval guard loop does not count %q: %s", table, evalArray)
		}
	}
	dropGuard := strings.Index(up, `IF eval_total_rows = 0 THEN`)
	if dropGuard < 0 {
		t.Fatal("eval tables are dropped without the all-empty guard")
	}
	for _, table := range evalTables {
		drop := `DROP TABLE IF EXISTS "` + table + `"`
		idx := strings.Index(up, drop)
		if idx < 0 {
			t.Fatalf("up migration missing %q", drop)
		}
		if idx < dropGuard {
			t.Fatalf("%q is not inside the all-empty eval guard", drop)
		}
	}

	downBytes, err := os.ReadFile(downs[0])
	if err != nil {
		t.Fatalf("read down migration: %v", err)
	}
	down := string(downBytes)
	for _, table := range []string{
		"parser_versions",
		"upstream_models",
		"upstream_targets",
		"datasets",
		"dataset_examples",
		"eval_runs",
		"experiment_runs",
		"scores",
	} {
		if !strings.Contains(down, `CREATE TABLE IF NOT EXISTS "`+table+`"`) {
			t.Fatalf("down migration does not recreate %q safely", table)
		}
	}
	if !strings.Contains(down, `ALTER TABLE "channel_configs" ADD COLUMN IF NOT EXISTS "allow_unknown_models"`) {
		t.Fatal("down migration does not re-add channel_configs.allow_unknown_models")
	}
}
