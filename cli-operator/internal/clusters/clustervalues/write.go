package clustervalues

import (
	"fmt"
	"os"
	"path/filepath"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// GeneratedDir is the layer of a cluster that join owns. Beside it,
// <valuesDir>/<id>/values holds the operator's overrides, which win over it,
// and <valuesDir>/<id>/bootstrap what is learned after the first install.
func GeneratedDir(valuesDir, id string) string { return filepath.Join(valuesDir, id, "generated") }

// WriteGenerated replaces a cluster's generated layer with files, by release
// name, so that a value which is no longer generated does not stay behind.
func WriteGenerated(valuesDir, id string, files map[string][]byte) error {
	if err := clusterconfig.ValidateID(id); err != nil {
		return fmt.Errorf("write the generated values: %w", err)
	}
	return writeLayer(GeneratedDir(valuesDir, id), files)
}

func writeLayer(target string, files map[string][]byte) (err error) {
	for release := range files {
		if len(validation.IsDNS1123Label(release)) > 0 {
			return fmt.Errorf("write the generated values: %q is not a release name", release)
		}
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("write the generated values: %w", err)
	}
	// Written aside first: a failure midway leaves the old layer whole.
	next, err := os.MkdirTemp(parent, ".generated-")
	if err != nil {
		return fmt.Errorf("write the generated values: %w", err)
	}
	defer func() {
		if cleanup := os.RemoveAll(next); cleanup != nil && err == nil {
			err = fmt.Errorf("write the generated values: %w", cleanup)
		}
	}()
	// The directory is shared, and holds no secret.
	if err := os.Chmod(next, 0o755); err != nil {
		return fmt.Errorf("write the generated values: %w", err)
	}
	for release, doc := range files {
		if err := os.WriteFile(filepath.Join(next, release+".yaml"), doc, 0o644); err != nil {
			return fmt.Errorf("write the generated values: %w", err)
		}
	}
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("write the generated values: %w", err)
	}
	if err := os.Rename(next, target); err != nil {
		return fmt.Errorf("write the generated values: %w", err)
	}
	return nil
}
