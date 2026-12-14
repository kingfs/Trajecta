package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/testgolden"
)

// TestCLIContractSnapshot freezes the CLI surface operators and scripts depend
// on: the help text of the five command groups, their JSON error envelope, and
// the exit code each path returns. A rename, a moved flag or a changed exit
// code must show up here as a reviewed diff instead of breaking a script.
func TestCLIContractSnapshot(t *testing.T) {
	roots := []string{"db", "audit", "analyze", "export", "auth"}
	var exitCodes []exitCodeCase

	for _, root := range roots {
		root := root
		t.Run(root+"-help", func(t *testing.T) {
			code, stdout, stderr := captureRunOutput(t, []string{root, "--help"})
			if code != 0 {
				t.Fatalf("%s --help exit = %d, stderr = %s", root, code, stderr)
			}
			if strings.TrimSpace(stdout) == "" {
				t.Fatalf("%s --help wrote nothing to stdout", root)
			}
			testgolden.AssertBytes(t, root+"-help.txt", []byte(stdout))
			exitCodes = append(exitCodes, exitCodeCase{Case: root + "-help", Exit: code})
		})

		t.Run(root+"-json-error", func(t *testing.T) {
			code, stdout, stderr := captureRunOutput(t, []string{root, "__unknown__", "--format", "json"})
			payload := strings.TrimSpace(stderr)
			if payload == "" {
				payload = strings.TrimSpace(stdout)
			}
			if !json.Valid([]byte(payload)) {
				t.Fatalf("%s JSON failure did not emit a JSON envelope:\nstdout: %s\nstderr: %s", root, stdout, stderr)
			}
			if code == 0 {
				t.Fatalf("%s with an unknown subcommand exited 0", root)
			}
			var envelope struct {
				OK    bool `json:"ok"`
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
				t.Fatalf("decode %s envelope: %v", root, err)
			}
			if envelope.OK || envelope.Error.Code == "" {
				t.Fatalf("%s envelope = %s, want ok=false with an error code", root, payload)
			}
			testgolden.AssertJSON(t, root+"-json-error", json.RawMessage(payload))
			exitCodes = append(exitCodes, exitCodeCase{Case: root + "-json-error", Exit: code})
		})
	}

	t.Run("exit-codes", func(t *testing.T) {
		testgolden.AssertJSON(t, "exit-codes", struct {
			Cases []exitCodeCase `json:"cases"`
		}{Cases: exitCodes})
	})
}

type exitCodeCase struct {
	Case string `json:"case"`
	Exit int    `json:"exit"`
}
