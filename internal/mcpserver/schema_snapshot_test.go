package mcpserver

import (
	"sort"
	"testing"

	"github.com/kingfs/Trajecta/internal/testgolden"
)

// TestToolSchemaSnapshot freezes the MCP tool contract: every tool name, its
// description and its inferred input schema. Agents call these tools by name
// and validate arguments against the schema, so a rename or a widened property
// is a breaking change and must show up as a reviewed diff.
func TestToolSchemaSnapshot(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	server := New(st, Options{})
	ctx := mcpTestAdminContext()
	session, err := connectClient(ctx, server)
	if err != nil {
		t.Fatalf("connectClient() error = %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(listed.Tools) != 23 {
		t.Fatalf("len(tools) = %d, want 23", len(listed.Tools))
	}

	tools := make([]toolSnapshot, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		tools = append(tools, toolSnapshot{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
		})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })

	testgolden.AssertJSON(t, "tools", struct {
		Tools []toolSnapshot `json:"tools"`
	}{Tools: tools})
}

type toolSnapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"input_schema"`
}
