package router

import "testing"

func TestModelAliasChainIsTruncated(t *testing.T) {
	normalized := normalizeModelAliases(map[string]string{"a": "b", "b": "c", "x": "y"})
	if normalized["a"] != "b" || normalized["x"] != "y" {
		t.Fatalf("one-hop aliases lost: %+v", normalized)
	}
	if _, ok := normalized["b"]; ok {
		t.Fatalf("chained alias b->c survived normalization: %+v", normalized)
	}
}

func TestModelAliasCycleAndFanInNormalization(t *testing.T) {
	// A direct cycle leaves no alias that has a defined one-hop target.
	cycle := normalizeModelAliases(map[string]string{"a": "b", "b": "a", "x": "y"})
	if _, ok := cycle["a"]; ok {
		t.Fatalf("cycle alias a survived normalization: %+v", cycle)
	}
	if _, ok := cycle["b"]; ok {
		t.Fatalf("cycle alias b survived normalization: %+v", cycle)
	}
	if cycle["x"] != "y" {
		t.Fatalf("unrelated one-hop alias lost: %+v", cycle)
	}

	// Fan-in is not a chain: only the alias that is itself a target is dropped.
	fanIn := normalizeModelAliases(map[string]string{"a": "c", "b": "c", "c": "d"})
	if fanIn["a"] != "c" || fanIn["b"] != "c" {
		t.Fatalf("fan-in aliases lost: %+v", fanIn)
	}
	if _, ok := fanIn["c"]; ok {
		t.Fatalf("chained alias c->d survived normalization: %+v", fanIn)
	}
}
