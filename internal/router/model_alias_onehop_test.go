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
