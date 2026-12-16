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

// A disabled alias is not projected into routing, so it must neither block a
// one-hop alias nor itself be blocked from being disabled. Re-enabling it
// re-runs the check and reports the chain.
func TestModelAliasOneHopIgnoresDisabledAliases(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	bc, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "b", TargetModel: "c", Enabled: true})
	if err != nil {
		t.Fatalf("UpsertModelAlias(b->c) error = %v", err)
	}
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "a", TargetModel: "b", Enabled: true}); err == nil {
		t.Fatal("UpsertModelAlias(a->b) accepted a chain through an enabled alias")
	}
	bc.Enabled = false
	if _, err := st.UpsertModelAlias(bc); err != nil {
		t.Fatalf("disabling b->c failed: %v", err)
	}
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "a", TargetModel: "b", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(a->b) rejected because of a disabled alias: %v", err)
	}
	bc.Enabled = true
	if _, err := st.UpsertModelAlias(bc); err == nil {
		t.Fatal("re-enabling b->c accepted the chain a->b->c")
	}
}

// Two channel-scoped aliases on different channels can never apply together;
// only overlapping scopes (same channel or a global row) form a chain.
func TestModelAliasOneHopChecksOnlyOverlappingChannels(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "b", TargetModel: "c", ChannelID: "y", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(b->c on y) error = %v", err)
	}
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "a", TargetModel: "b", ChannelID: "x", Enabled: true}); err != nil {
		t.Fatalf("UpsertModelAlias(a->b on x) rejected across disjoint channels: %v", err)
	}
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "a2", TargetModel: "b", ChannelID: "y", Enabled: true}); err == nil {
		t.Fatal("UpsertModelAlias(a2->b on y) accepted a chain on the same channel")
	}
	if _, err := st.UpsertModelAlias(ModelAliasRecord{Alias: "a3", TargetModel: "b", Enabled: true}); err == nil {
		t.Fatal("UpsertModelAlias(a3->b global) accepted a chain that overlaps channel y")
	}
}
