package schema

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/testgolden"
)

// TestStructureDoc keeps docs/XIR_STRUCTURE.md equal to the structure the code
// actually builds. The document used to be an 849-line React page; moving it to
// docs/ only helps if it cannot drift, so the test regenerates it and compares
// bytes. Refresh it deliberately with:
//
//	go test ./pkg/xir/schema -run TestStructureDoc -update
func TestStructureDoc(t *testing.T) {
	structure := Build()
	rendered := renderMarkdown(structure)

	if strings.Count(rendered, "\n|") < 3*4 {
		t.Fatalf("rendered document has too few table rows to be the structure document:\n%s", rendered)
	}
	if !strings.Contains(rendered, "hook.Point") {
		t.Fatal("rendered document does not mention the hook.Point vocabulary")
	}

	path := filepath.Join("..", "..", "..", "docs", "XIR_STRUCTURE.md")
	if testgolden.Updating() {
		if err := os.WriteFile(path, []byte(rendered), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		t.Logf("updated %s", path)
		return
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update to generate it)", path, err)
	}
	if !bytes.Equal(committed, []byte(rendered)) {
		t.Fatalf("%s is stale; run `go test ./pkg/xir/schema -run TestStructureDoc -update` and review the diff", path)
	}
}

func renderMarkdown(structure *Structure) string {
	var out strings.Builder
	out.WriteString("# XIR 逻辑结构（`pkg/xir/schema`）\n\n")
	out.WriteString("> 本文由 `go test ./pkg/xir/schema -run TestStructureDoc -update` 从代码生成，请勿手改。\n")
	out.WriteString("> 描述的是协议中立的 Exchange IR 静态形状；它不解析、不解码、不携带任何流量数据。\n\n")

	out.WriteString("## 概览\n\n")
	out.WriteString("| 项 | 值 |\n|---|---|\n")
	fmt.Fprintf(&out, "| 结构版本 | `%d` |\n", structure.Version)
	fmt.Fprintf(&out, "| 根节点 | `%s` |\n", structure.Root)
	fmt.Fprintf(&out, "| 节点数 | %d |\n", len(structure.Nodes))
	fmt.Fprintf(&out, "| hook.Point 数 | %d |\n\n", len(structure.Points))

	out.WriteString("## 两种表示\n\n")
	out.WriteString("| id | 名称 | 说明 |\n|---|---|---|\n")
	for _, representation := range structure.Representations {
		fmt.Fprintf(&out, "| `%s` | %s | %s |\n",
			representation.ID,
			escapeCell(localizedName(representation.Name, representation.NameZh)),
			escapeCell(localizedDescription(representation.Description, representation.DescriptionZh)),
		)
	}
	out.WriteString("\n")

	out.WriteString("## 节点树\n\n")
	out.WriteString("路径以 `/` 连接；`hook.Point` 是该节点在审计投影里对应的检测点，空表示没有文本检测点（如 sealed 内容）。\n\n")
	out.WriteString("| 路径 | kind | 类型 | 名称 | hook.Point | 标志 | 说明 |\n|---|---|---|---|---|---|---|\n")
	byID := make(map[string]Node, len(structure.Nodes))
	for _, node := range structure.Nodes {
		byID[node.ID] = node
	}
	var walk func(id, path string, depth int, seen map[string]bool)
	walk = func(id, path string, depth int, seen map[string]bool) {
		node, ok := byID[id]
		if !ok || seen[id] {
			return
		}
		seen[id] = true
		displayPath := id
		if path != "" {
			displayPath = path + "/" + id
		}
		if depth > 0 {
			displayPath = path + "/" + strings.Repeat("·", depth) + id
		}
		point := string(node.Point)
		if point == "" {
			point = "—"
		}
		flags := "—"
		if len(node.Flags) > 0 {
			flags = strings.Join(node.Flags, ", ")
		}
		fmt.Fprintf(&out, "| `%s` | %s | `%s` | %s | %s | %s | %s |\n",
			escapeCell(displayPath),
			node.Kind,
			node.Type,
			escapeCell(localizedName(node.Name, node.NameZh)),
			point,
			flags,
			escapeCell(localizedDescription(node.Description, node.DescriptionZh)),
		)
		for _, child := range node.Children {
			walk(child, displayPath, depth+1, seen)
		}
	}
	walk(structure.Root, "", 0, map[string]bool{})
	out.WriteString("\n")

	out.WriteString("## Hook 点\n\n")
	out.WriteString("`保留` 表示该点属于词表但当前审计投影没有生产者：扫描器不得声明它，观察类检测器仍可把它当作目录元数据。\n\n")
	out.WriteString("| Point | 区段 | 名称 | 说明 | 保留 | 映射节点数 |\n|---|---|---|---|---|---|\n")
	nodeCounts := make(map[string]int, len(structure.Points))
	for _, node := range structure.Nodes {
		if node.Point != "" {
			nodeCounts[string(node.Point)]++
		}
	}
	for _, point := range structure.Points {
		reserved := "否"
		if point.Reserved {
			reserved = "是"
		}
		fmt.Fprintf(&out, "| `%s` | %s | %s | %s | %s | %d |\n",
			point.Point,
			escapeCell(point.Section),
			escapeCell(localizedName(point.Name, point.NameZh)),
			escapeCell(localizedDescription(point.Description, point.DescriptionZh)),
			reserved,
			nodeCounts[string(point.Point)],
		)
	}
	out.WriteString("\n")

	out.WriteString("## 与检测插件的关系\n\n")
	out.WriteString("检测插件在 catalog 里声明自己作用的 hook.Point 集合；审计投影把节点映射到 point 后，只在该 point 上运行对应插件。\n")
	out.WriteString("`sealed` 节点在投影里没有 `Text`，因此结构上就不会进入文本检测，而不是靠运行时跳过。\n")
	return out.String()
}

func localizedName(name, nameZh string) string {
	if nameZh == "" {
		return name
	}
	if name == "" {
		return nameZh
	}
	return nameZh + "（" + name + "）"
}

func localizedDescription(description, descriptionZh string) string {
	if descriptionZh != "" {
		return descriptionZh
	}
	return description
}

func escapeCell(value string) string {
	value = strings.ReplaceAll(value, "|", "\\|")
	value = strings.ReplaceAll(value, "\n", " ")
	return value
}
