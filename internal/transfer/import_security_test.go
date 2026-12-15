package transfer

import (
	"archive/tar"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type securityBundleEntry struct {
	name string
	body string
}

func writeSecurityBundle(t *testing.T, entries ...securityBundleEntry) string {
	t.Helper()
	return writeSecurityBundleWithType(t, tar.TypeReg, entries...)
}

func writeSecurityBundleWithType(t *testing.T, cassetteType byte, entries ...securityBundleEntry) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "security.tar")
	file, err := os.Create(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := tar.NewWriter(file)
	manifest, err := json.Marshal(Manifest{
		Format: BundleFormat, CreatedAt: time.Now().UTC(),
		SourceOutputDir: "/source/traces", Window: Window{All: true}, Compression: compressionNone,
	})
	if err != nil {
		t.Fatal(err)
	}
	entries = append([]securityBundleEntry{{entryManifest, string(manifest)}}, entries...)
	for _, entry := range entries {
		entryType := cassetteType
		if entry.name == entryManifest {
			entryType = tar.TypeReg
		}
		if err := writer.WriteHeader(&tar.Header{
			Name: entry.name, Mode: 0o600, Size: int64(len(entry.body)),
			Typeflag: entryType, ModTime: time.Unix(1700000000, 0),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func TestValidateCassetteRelativePath(t *testing.T) {
	for input, want := range map[string]string{
		"trace.http": "trace.http", "nested/trace.http": "nested/trace.http", `nested\trace.http`: "nested/trace.http",
		"mock:39099/mock-gpt/2026/12/15/a.http": "mock_39099/mock-gpt/2026/12/15/a.http",
	} {
		got, err := validateCassetteRelativePath(input)
		if err != nil || got != want {
			t.Fatalf("validate(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", ".", "..", "../x.http", "/x.http", "a//x.http", "a/./x.http", "a/../x.http", `\\host\x.http`, "C:x.http", "a\x00.http", "trace_index.secret"} {
		if _, err := validateCassetteRelativePath(input); err == nil {
			t.Errorf("accepted invalid path %q", input)
		}
	}
}

func TestImportIgnoresNonRegularCassette(t *testing.T) {
	for _, entryType := range []byte{tar.TypeDir, tar.TypeSymlink, tar.TypeLink, tar.TypeFifo} {
		for _, apply := range []bool{false, true} {
			target := newTargetStore(t)
			bundle := writeSecurityBundleWithType(t, entryType, securityBundleEntry{entryCassettesPrefix + "not-regular.http", ""})
			if _, err := Import(context.Background(), target, target.OutputDir(), ImportOptions{Bundle: bundle, Apply: apply}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(target.OutputDir(), "not-regular.http")); !os.IsNotExist(err) {
				t.Errorf("materialized cassette type %d with apply=%v: %v", entryType, apply, err)
			}
		}
	}
}

func TestImportRejectsCassetteTraversal(t *testing.T) {
	for _, apply := range []bool{false, true} {
		for _, rel := range []string{"../escape.http", "a/../../escape.http", `/absolute.http`, `a\..\..\escape.http`, "C:/escape.http", ".", "trace_index.keys.json"} {
			t.Run(rel+map[bool]string{false: "/dry-run", true: "/apply"}[apply], func(t *testing.T) {
				target := newTargetStore(t)
				bundle := writeSecurityBundle(t, securityBundleEntry{entryCassettesPrefix + rel, "x"})
				if _, err := Import(context.Background(), target, target.OutputDir(), ImportOptions{Bundle: bundle, Apply: apply}); err == nil {
					t.Fatal("import accepted an unsafe cassette path")
				}
				outside := filepath.Join(target.OutputDir(), "..", "escape.http")
				if _, err := os.Stat(outside); !os.IsNotExist(err) {
					t.Fatalf("outside file was touched: %v", err)
				}
			})
		}
	}
}

func TestImportRejectsCassetteSymlinkEscape(t *testing.T) {
	for _, apply := range []bool{false, true} {
		t.Run(map[bool]string{false: "dry-run", true: "apply"}[apply], func(t *testing.T) {
			target := newTargetStore(t)
			outside := t.TempDir()
			if err := os.Symlink(outside, filepath.Join(target.OutputDir(), "link")); err != nil {
				t.Fatal(err)
			}
			bundle := writeSecurityBundle(t, securityBundleEntry{entryCassettesPrefix + "link/escape.http", "x"})
			if _, err := Import(context.Background(), target, target.OutputDir(), ImportOptions{Bundle: bundle, Apply: apply}); err == nil {
				t.Fatal("import accepted a symlink outside the output directory")
			}
			if _, err := os.Stat(filepath.Join(outside, "escape.http")); !os.IsNotExist(err) {
				t.Fatalf("outside file was touched: %v", err)
			}
		})
	}
}

func TestImportRollbackRestoresOverwrittenCassette(t *testing.T) {
	target := newTargetStore(t)
	path := filepath.Join(target.OutputDir(), "existing.http")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := writeSecurityBundle(t,
		securityBundleEntry{entryCassettesPrefix + "existing.http", "replacement"},
		securityBundleEntry{entryCassettesPrefix + "new.http", "new"},
		securityBundleEntry{"unexpected", "fail after replacing the cassette"},
	)
	if _, err := Import(context.Background(), target, target.OutputDir(), ImportOptions{Bundle: bundle, Apply: true}); err == nil {
		t.Fatal("import accepted an unexpected entry")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original" {
		t.Fatalf("original cassette was not restored: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(target.OutputDir(), "new.http")); !os.IsNotExist(err) {
		t.Fatalf("new cassette survived rollback: %v", err)
	}
	for _, pattern := range []string{"*.importing*", "*.import-backup*"} {
		matches, err := filepath.Glob(filepath.Join(target.OutputDir(), pattern))
		if err != nil || len(matches) != 0 {
			t.Fatalf("import left temporary files: %v, %v", matches, err)
		}
	}
}

func TestTargetCassettePathRejectsTraversal(t *testing.T) {
	state := newImportState(context.Background(), nil, NewDiscardLogger(), t.TempDir(), false, &ImportResult{}, nil)
	state.manifest = &Manifest{SourceOutputDir: "/source/traces"}
	for _, source := range []string{"/source/traces/../escape.http", `/source/traces/a\..\..\escape.http`, "/other/traces/../../escape.http"} {
		if _, _, err := state.targetCassettePath(source); err == nil {
			t.Fatalf("accepted unsafe database cassette path %q", source)
		}
	}
}

func TestImportUsesPrivateFilesAndSafeTemporaryPaths(t *testing.T) {
	target := newTargetStore(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target.OutputDir(), "new.http.importing")); err != nil {
		t.Fatal(err)
	}
	bundle := writeSecurityBundle(t,
		securityBundleEntry{entryCassettesPrefix + "new.http", "new"},
		securityBundleEntry{entryCassettesPrefix + "nested/new.http", "new"},
	)
	if _, err := Import(context.Background(), target, target.OutputDir(), ImportOptions{Bundle: bundle, Apply: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "untouched" {
		t.Fatalf("import followed a temporary-file symlink: %q, %v", data, err)
	}
	for rel, mode := range map[string]os.FileMode{"new.http": 0o600, "nested": 0o700, "nested/new.http": 0o600} {
		info, err := os.Stat(filepath.Join(target.OutputDir(), rel))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("permissions for %s = %v, want %v", rel, info.Mode().Perm(), mode)
		}
	}
}

func TestImportDryRunDoesNotCreateOutputDirectory(t *testing.T) {
	target := newTargetStore(t)
	output := filepath.Join(t.TempDir(), "missing")
	bundle := writeSecurityBundle(t, securityBundleEntry{entryCassettesPrefix + "new.http", "new"})
	if _, err := Import(context.Background(), target, output, ImportOptions{Bundle: bundle}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("dry-run created the output directory: %v", err)
	}
}
