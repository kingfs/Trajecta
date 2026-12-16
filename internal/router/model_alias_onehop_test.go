package router

import "testing"

// Stored chains are historical data: the write-time guard rejects new ones, but
// an existing row is not truncated or rewritten during routing normalization.
func TestModelAliasChainIsPreserved(t *testing.T) {
	normalized := normalizeModelAliases(map[string]string{"a": "b", "b": "c", "x": "y"})
	if normalized["a"] != "b" || normalized["b"] != "c" || normalized["x"] != "y" {
		t.Fatalf("historical alias rows changed during normalization: %+v", normalized)
	}
}

func TestModelAliasCycleAndFanInNormalization(t *testing.T) {
	// Resolution is a single map lookup, so a stored cycle is harmless here and
	// must not be rewritten on read.
	cycle := normalizeModelAliases(map[string]string{"a": "b", "b": "a", "x": "y"})
	if cycle["a"] != "b" || cycle["b"] != "a" || cycle["x"] != "y" {
		t.Fatalf("historical cycle rows changed during normalization: %+v", cycle)
	}

	// Fan-in is not a chain and must stay untouched as well.
	fanIn := normalizeModelAliases(map[string]string{"a": "c", "b": "c", "c": "d"})
	if fanIn["a"] != "c" || fanIn["b"] != "c" || fanIn["c"] != "d" {
		t.Fatalf("fan-in alias rows changed during normalization: %+v", fanIn)
	}
}
