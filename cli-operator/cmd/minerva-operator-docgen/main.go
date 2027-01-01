// Command minerva-operator-docgen regenerates the minerva-operator CLI's
// Markdown reference (docs/design/docs-portal-design.md 3.2) from its cobra
// command tree. Run via `make docs`; output is committed under
// web/packages/docs-content/generated/cli-operator/.
package main

import (
	"log"
	"os"

	"github.com/spf13/cobra/doc"

	"github.com/lon9/minerva/cli-operator/internal/rootcmd"
)

const outDir = "web/packages/docs-content/generated/cli-operator"

func main() {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		log.Fatalf("mkdir %s: %v", outDir, err)
	}
	root := rootcmd.NewRootCommand("dev")
	root.DisableAutoGenTag = true
	if err := doc.GenMarkdownTree(root, outDir); err != nil {
		log.Fatalf("generate minerva-operator CLI reference markdown: %v", err)
	}
}
