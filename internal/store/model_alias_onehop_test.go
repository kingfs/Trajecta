package store

import (
	"strings"
	"testing"
)

func TestModelAliasOneHop(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "a", TargetModel: "b", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(a->b) error = %v", err)
	}
	// B is now a target; making B an alias would create a->b->c.
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "b", TargetModel: "c", Enabled: true}); err == nil {
		t.Fatal("UpsertModelAlias(b->c) accepted a chain")
	} else if !strings.Contains(err.Error(), "only one hop is supported") {
		t.Fatalf("UpsertModelAlias(b->c) error = %q, want one-hop explanation", err)
	}
	// An unrelated one-hop alias is still accepted, including a second alias
	// that points at the same target (that is a fan-in, not a chain).
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "x", TargetModel: "y", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(x->y) error = %v", err)
	}
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "z", TargetModel: "b", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(z->b) error = %v", err)
	}

	// The other direction: an alias may not be added on top of an existing alias.
	st2, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("open second store: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	if _, err := st2.UpsertModelAlias(ModelAliasRecord{Alias: "b", TargetModel: "c", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(b->c) error = %v", err)
	}
	if _, err := st2.UpsertModelAlias(ModelAliasRecord{Alias: "a", TargetModel: "b", Enabled: true}); err == nil {
		t.Fatal("UpsertModelAlias(a->b) accepted an alias as its target")
	} else if !strings.Contains(err.Error(), "target is itself an alias") {
		t.Fatalf("UpsertModelAlias(a->b) error = %q, want target-is-alias explanation", err)
	}
}
