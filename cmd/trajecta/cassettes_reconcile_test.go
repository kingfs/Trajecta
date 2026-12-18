package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeReconcileConfig(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("trace:\n  output_dir: %q\ndatabase:\n  driver: sqlite\n  dsn: %q\n  auto_migrate: true\n",
		dir, filepath.Join(dir, "trajecta.sqlite3"))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(config) error = %v", err)
	}
	return path
}

func writeReconcileCLICassette(t *testing.T, path, requestID string, mtime time.Time) {
	t.Helper()
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = requestID
	header.Meta.Time = mtime.UTC()
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	content := string(prelude) +
		"POST /v1/responses HTTP/1.1\r\nHost: example.test\r\n\r\n" + "{}\n" +
		"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n" + `{"id":"resp"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(cassette) error = %v", err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatalf("Chtimes(%q) error = %v", path, err)
		}
	}
}

func executeTrajecta(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := newRootCommand()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

type reconcileEnvelope struct {
	OK      bool   `json:"ok"`
	Command string `json:"command"`
	Result  struct {
		Scanned int  `json:"scanned"`
		Added   int  `json:"added"`
		Missing int  `json:"missing"`
		Orphan  int  `json:"orphan"`
		DryRun  bool `json:"dry_run"`
	} `json:"result"`
}

func runReconcileJSON(t *testing.T, configPath string, extra ...string) reconcileEnvelope {
	t.Helper()
	args := []string{"--config", configPath, "--no-env", "--format", "json"}
	args = append(args, extra...)
	args = append(args, "cassettes", "reconcile")
	stdout, stderr, err := executeTrajecta(t, args...)
	if err != nil {
		t.Fatalf("execute(%v) error = %v, stderr = %s", args, err, stderr)
	}
	var envelope reconcileEnvelope
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode envelope %q: %v", stdout, err)
	}
	if !envelope.OK {
		t.Fatalf("envelope ok = false: %s", stdout)
	}
	return envelope
}

func TestCassetteReconcileHelpDocumentsDryRunDefaultAndFlags(t *testing.T) {
	for _, path := range [][]string{
		{"cassettes", "reconcile", "--help"},
		{"upgrade", "cassettes", "reconcile", "--help"},
	} {
		stdout, stderr, err := executeTrajecta(t, path...)
		if err != nil {
			t.Fatalf("%v error = %v, stderr = %s", path, err, stderr)
		}
		for _, want := range []string{
			"reconcile compares the .http cassettes",
			"scanned",
			"added",
			"missing",
			"orphan",
			"dry run unless --apply is passed",
			"--apply",
			"--since",
			"never deletes index rows or cassettes",
		} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%v help missing %q:\n%s", path, want, stdout)
			}
		}
		if strings.Contains(stdout, "--dry-run") {
			t.Fatalf("%v help still advertises --dry-run:\n%s", path, stdout)
		}
	}
}

func TestCassetteReconcileRejectsInvalidSince(t *testing.T) {
	configPath := writeReconcileConfig(t, t.TempDir())
	_, _, err := executeTrajecta(t, "--config", configPath, "--no-env", "cassettes", "reconcile", "--since", "not-a-timestamp")
	if err == nil {
		t.Fatal("reconcile --since not-a-timestamp succeeded, want a usage error")
	}
	if !strings.Contains(err.Error(), "--since") || !strings.Contains(err.Error(), "RFC3339") {
		t.Fatalf("error = %q, want it to name --since and RFC3339", err.Error())
	}
}

func TestCassetteReconcileDryRunApplyAndOrphan(t *testing.T) {
	dir := t.TempDir()
	configPath := writeReconcileConfig(t, dir)
	cassettePath := filepath.Join(dir, "new.http")
	writeReconcileCLICassette(t, cassettePath, "cli-reconcile", time.Now().UTC())

	dry := runReconcileJSON(t, configPath)
	if dry.Command != "cassettes reconcile" {
		t.Fatalf("command = %q, want cassettes reconcile", dry.Command)
	}
	if dry.Result.Scanned != 1 || dry.Result.Added != 1 || !dry.Result.DryRun {
		t.Fatalf("dry result = %+v, want scanned=1 added=1 dry_run=true", dry.Result)
	}
	again := runReconcileJSON(t, configPath)
	if again.Result.Added != 1 {
		t.Fatalf("second dry result added = %d, want 1; the dry run must not index the cassette", again.Result.Added)
	}

	applied := runReconcileJSON(t, configPath, "--apply")
	if applied.Result.Added != 1 || applied.Result.DryRun {
		t.Fatalf("apply result = %+v, want added=1 dry_run=false", applied.Result)
	}
	afterApply := runReconcileJSON(t, configPath)
	if afterApply.Result.Added != 0 {
		t.Fatalf("added after apply = %d, want 0", afterApply.Result.Added)
	}

	if err := os.Remove(cassettePath); err != nil {
		t.Fatalf("Remove(%q) error = %v", cassettePath, err)
	}
	orphan := runReconcileJSON(t, configPath)
	if orphan.Result.Scanned != 0 || orphan.Result.Orphan != 1 || orphan.Result.Missing != 0 {
		t.Fatalf("orphan result = %+v, want scanned=0 orphan=1 missing=0", orphan.Result)
	}
}

func TestCassetteReconcileSinceFiltersByMtime(t *testing.T) {
	dir := t.TempDir()
	configPath := writeReconcileConfig(t, dir)
	now := time.Now().Truncate(time.Second)
	writeReconcileCLICassette(t, filepath.Join(dir, "old.http"), "cli-old", now.Add(-2*time.Hour))
	writeReconcileCLICassette(t, filepath.Join(dir, "new.http"), "cli-new", now)

	since := now.Add(-30 * time.Minute).Format(time.RFC3339)
	result := runReconcileJSON(t, configPath, "--since", since)
	if result.Result.Scanned != 1 || result.Result.Added != 1 {
		t.Fatalf("since result = %+v, want scanned=1 added=1", result.Result)
	}
}
