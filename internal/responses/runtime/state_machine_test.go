package runtime

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// responseStatusVocabulary is the six-state Responses lifecycle. A status
// written by the runtime must be one of these; the test reads runtime.go and
// fails on anything else.
var responseStatusVocabulary = map[string]bool{
	"queued":      true,
	"in_progress": true,
	"completed":   true,
	"failed":      true,
	"incomplete":  true,
	"cancelled":   true,
}

func TestResponseStatusMachine(t *testing.T) {
	t.Run("finish reasons map to the documented states", func(t *testing.T) {
		cases := []struct {
			finishReason string
			status       string
			detail       string
		}{
			{finishReason: "stop", status: "completed"},
			{finishReason: "", status: "completed"},
			{finishReason: "length", status: "incomplete", detail: "max_output_tokens"},
			{finishReason: "content_filter", status: "incomplete", detail: "content_filter"},
			{finishReason: "LENGTH", status: "incomplete", detail: "max_output_tokens"},
		}
		for _, tc := range cases {
			status, incomplete := responseStatusFromFinishReason(tc.finishReason)
			if status != tc.status {
				t.Fatalf("responseStatusFromFinishReason(%q) = %q, want %q", tc.finishReason, status, tc.status)
			}
			if !responseStatusVocabulary[status] {
				t.Fatalf("finish reason %q produced out-of-vocabulary status %q", tc.finishReason, status)
			}
			if tc.detail == "" {
				if incomplete != nil {
					t.Fatalf("finish reason %q produced unexpected incomplete details %+v", tc.finishReason, incomplete)
				}
				continue
			}
			if incomplete == nil || incomplete.Reason != tc.detail {
				t.Fatalf("finish reason %q incomplete details = %+v, want reason %q", tc.finishReason, incomplete, tc.detail)
			}
		}
	})

	t.Run("runtime status literals stay inside the vocabulary", func(t *testing.T) {
		path := filepath.Join(".", "runtime.go")
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		seen := map[string]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			// Only response-shaped literals carry the Responses lifecycle; a
			// tool-call audit row has its own "rejected" status.
			typeName := ""
			if ident, ok := literal.Type.(*ast.Ident); ok {
				typeName = ident.Name
			} else if selector, ok := literal.Type.(*ast.SelectorExpr); ok {
				typeName = selector.Sel.Name
			}
			if !strings.Contains(typeName, "Response") {
				return true
			}
			for _, element := range literal.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := pair.Key.(*ast.Ident)
				if !ok || key.Name != "Status" {
					continue
				}
				value, ok := pair.Value.(*ast.BasicLit)
				if !ok || value.Kind != token.STRING {
					continue
				}
				status := value.Value
				status = status[1 : len(status)-1]
				seen[status] = true
				if !responseStatusVocabulary[status] && !eventStatusVocabulary()[status] {
					t.Fatalf("runtime writes status %q that is neither a response state nor an event state", status)
				}
			}
			return true
		})
		if len(seen) == 0 {
			t.Fatal("found no Status literals in runtime.go; the scan is broken")
		}
		// At least the in-progress response state is written by the runtime.
		if !seen["in_progress"] {
			t.Fatalf("runtime no longer writes in_progress: %v", seen)
		}
	})

	t.Run("event status vocabulary matches the closed set", func(t *testing.T) {
		for _, status := range []string{"started", "in_progress", "completed", "failed", "skipped"} {
			if got := NormalizeExecutionEventStatus(status); got != status {
				t.Fatalf("NormalizeExecutionEventStatus(%q) = %q", status, got)
			}
		}
		if got := NormalizeExecutionEventStatus("auto_triggered"); got != "started" {
			t.Fatalf("legacy auto_triggered normalized to %q", got)
		}
	})
}

func eventStatusVocabulary() map[string]bool {
	return map[string]bool{
		"started":     true,
		"in_progress": true,
		"completed":   true,
		"failed":      true,
		"skipped":     true,
	}
}
