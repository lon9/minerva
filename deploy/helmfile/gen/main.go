// Command gen writes the helmfiles of deploy/helmfile (helmfile.Targets: the single cluster, the
// Platform, a workload cluster and the dedicated Storage and NATS clusters) from their manifests.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/lon9/minerva/deploy/helmfile"
)

func main() {
	for _, t := range helmfile.Targets {
		if err := write(t); err != nil {
			fmt.Fprintf(os.Stderr, "gen: %v\n", err)
			os.Exit(1)
		}
	}
}

func write(t helmfile.Target) error {
	body, err := t.Render(".")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join("deploy/helmfile", t.Output), []byte(body), 0o644)
}
