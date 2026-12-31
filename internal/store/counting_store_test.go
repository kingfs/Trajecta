package store

import (
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/kingfs/Trajecta/ent/dao"
)

// openCountingTestStore opens the test SQLite store with both its raw *sql.DB
// and its ent client backed by one counting pool, so a test can count every
// statement a read issues regardless of whether it goes through the ent client
// or the raw store helpers.
func openCountingTestStore(t *testing.T, dir string, rec *detailQueryRecorder) *Store {
	t.Helper()
	base, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = base.Close() })
	pool, err := openCountingSQLitePool(base.dbPath, rec)
	if err != nil {
		t.Fatalf("openCountingSQLitePool() error = %v", err)
	}
	counted := &Store{
		db:                    &rebindingDB{DB: pool, driver: "sqlite"},
		client:                dao.NewClient(dao.Driver(entsql.OpenDB(dialect.SQLite, pool))),
		outputDir:             base.outputDir,
		dbPath:                base.dbPath,
		driver:                "sqlite",
		secrets:               base.secrets,
		shared:                base.shared,
		useSessionSummaryRead: base.useSessionSummaryRead,
	}
	t.Cleanup(func() { _ = counted.Close() })
	return counted
}
