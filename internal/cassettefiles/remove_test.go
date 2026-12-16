package cassettefiles

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "inside.http")
	if err := os.WriteFile(inside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.http")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	notHTTP := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(notHTTP, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := Remove(root, []string{inside, outside, notHTTP})
	if result.Deleted != 1 || result.FreedBytes == 0 {
		t.Fatalf("Remove() result = %+v, want one deleted file", result)
	}
	if len(result.Skipped) != 2 {
		t.Fatalf("skipped = %v, want the outside path and the non-.http file", result.Skipped)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatal("the in-tree cassette survived")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("Remove() deleted a path outside the trace output dir")
	}
	if _, err := os.Stat(notHTTP); err != nil {
		t.Fatal("Remove() deleted a non-cassette file")
	}
}

func TestRemoveIgnoresMissingCassette(t *testing.T) {
	root := t.TempDir()
	result := Remove(root, []string{filepath.Join(root, "gone.http")})
	if result.Deleted != 0 || len(result.Failures) != 0 || len(result.Skipped) != 0 {
		t.Fatalf("Remove(missing) result = %+v, want a silent no-op", result)
	}
}
