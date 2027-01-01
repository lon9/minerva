// Command mcp-docgen regenerates the MCP tool reference
// (docs/design/docs-portal-design.md 3.3) by calling protomcp.ResolveTools for the
// operator audience, which is the superset of the tenant one (every tool, with
// its own operator_only flag). Run via `make docs`; output is committed under
// web/packages/docs-content/generated/mcp/{tenant,operator}/: each audience dir has an
// index.json listing its tools' names and tools/<name>.json holding one full descriptor
// that the Web Consoles load on demand. Tools are split by operator_only so the tenant
// Web Console bundle never contains an operator-only tool. The blank import of
// sdk/go is for its proto-registration side effects (transitively importing the
// generated iam/project pb packages), the same mechanism cmd/mcp-adapter/main.go
// relies on to populate protoregistry.GlobalFiles.
package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

const outDir = "web/packages/docs-content/generated/mcp"

type indexEntry struct {
	Name         string `json:"name"`
	OperatorOnly bool   `json:"operator_only"`
}

func main() {
	// Drop files of tools that no longer exist (and the former unsplit index.json/tools/).
	if err := os.RemoveAll(outDir); err != nil {
		log.Fatalf("clean %s: %v", outDir, err)
	}
	for _, audience := range []string{"tenant", "operator"} {
		if err := os.MkdirAll(filepath.Join(outDir, audience, "tools"), 0o755); err != nil {
			log.Fatalf("mkdir %s/%s/tools: %v", outDir, audience, err)
		}
	}

	tools, err := protomcp.ResolveTools(protoregistry.GlobalFiles, protomcp.AudienceOperator)
	if err != nil {
		log.Fatalf("resolve MCP tools: %v", err)
	}

	indexes := map[string][]indexEntry{"tenant": {}, "operator": {}}
	for _, tool := range tools {
		audience := "tenant"
		if tool.OperatorOnly {
			audience = "operator"
		}
		indexes[audience] = append(indexes[audience], indexEntry{Name: tool.Name, OperatorOnly: tool.OperatorOnly})
		writeJSON(filepath.Join(outDir, audience, "tools", tool.Name+".json"), tool)
	}
	for audience, index := range indexes {
		writeJSON(filepath.Join(outDir, audience, "index.json"), index)
	}
}

func writeJSON(path string, v any) {
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		log.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		log.Fatalf("write %s: %v", path, err)
	}
}
