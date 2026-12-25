package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kingfs/Trajecta/internal/testgolden"
)

// TestCLIHelpSnapshots freezes the --help text of every command group that did
// not have a snapshot in Task 0.7. The files live under testdata/help so a diff
// is reviewable; `go test -run TestCLIHelpSnapshots -update` rewrites them.
func TestCLIHelpSnapshots(t *testing.T) {
	// The retired `cassettes` group no longer exists; `analyze` covers the
	// cassette re-derivation surface it used to own.
	commands := []string{"analyze", "config", "doctor", "models", "provider", "schema", "stats", "tools"}
	for _, command := range commands {
		command := command
		t.Run(command, func(t *testing.T) {
			code, stdout, stderr := captureRunOutput(t, []string{command, "--help"})
			if code != 0 {
				t.Fatalf("%s --help exit = %d, stderr = %s", command, code, stderr)
			}
			if stdout == "" {
				t.Fatalf("%s --help wrote nothing to stdout", command)
			}
			path := filepath.Join("testdata", "help", command+"-help.txt")
			if testgolden.Updating() {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(path, []byte(stdout), 0o644); err != nil {
					t.Fatalf("write snapshot: %v", err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read snapshot %s: %v (run with -update to create it)", path, err)
			}
			if string(want) != stdout {
				t.Fatalf("%s --help drifted from %s", command, path)
			}
		})
	}
}
