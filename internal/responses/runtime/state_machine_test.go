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
			{finishReason: " Length ", status: "incomplete", detail: "max_output_tokens"},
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
		paths, err := filepath.Glob("*.go")
		if err != nil {
			t.Fatalf("glob runtime sources: %v", err)
		}
		seen := map[string]bool{}
		scanned := 0
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			scanned++
			ast.Inspect(file, func(node ast.Node) bool {
				literal, ok := node.(*ast.CompositeLit)
				if !ok {
					return true
				}
				// Only response-shaped literals carry the Responses lifecycle;
				// a tool-call audit row has its own "rejected" status.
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
					status := strings.Trim(value.Value, "`\"")
					seen[status] = true
					if !responseStatusVocabulary[status] {
						t.Fatalf("%s writes response status %q outside the Responses vocabulary", path, status)
					}
				}
				return true
			})
		}
		if scanned == 0 {
			t.Fatal("found no runtime sources to scan")
		}
		if len(seen) == 0 {
			t.Fatal("found no Response.Status literals; the scan is broken")
		}
		// At least the in-progress response state is written by the runtime.
		if !seen["in_progress"] {
			t.Fatalf("runtime no longer writes in_progress: %v", seen)
		}
	})
}
