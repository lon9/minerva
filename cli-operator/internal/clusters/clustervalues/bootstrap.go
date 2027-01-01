package clustervalues

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// BootstrapDir is the layer of what is learned after a cluster's first
// install, such as the ids of its Hydra clients. It wins over every other
// layer.
func BootstrapDir(valuesDir, id string) string { return filepath.Join(valuesDir, id, "bootstrap") }

const bootstrapHeader = "# What was learned after the first install; wins over the other layers.\n"

// ReadBootstrapValues reads a release's file of the bootstrap layer, empty if
// there is none.
func ReadBootstrapValues(valuesDir, id, release string) (map[string]any, error) {
	path := filepath.Join(BootstrapDir(valuesDir, id), release+".yaml")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the bootstrap values: %w", err)
	}
	var values map[string]any
	if err := yaml.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("read the bootstrap values %s: %w", path, err)
	}
	if values == nil {
		values = map[string]any{}
	}
	return values, nil
}

// StringValue is the string at path in values, "" if there is none.
func StringValue(values map[string]any, path ...string) string {
	var value any = values
	for _, field := range path {
		fields, _ := value.(map[string]any)
		value = fields[field]
	}
	text, _ := value.(string)
	return text
}

// SetBootstrapValue sets one string in a release's file of the bootstrap layer
// for each of paths, and keeps what else the file holds, but not its comments.
// A file that holds the values already is not rewritten.
func SetBootstrapValue(valuesDir, id, release, value string, paths ...[]string) error {
	if err := clusterconfig.ValidateID(id); err != nil {
		return fmt.Errorf("write the bootstrap values: %w", err)
	}
	values, err := ReadBootstrapValues(valuesDir, id, release)
	if err != nil {
		return err
	}
	changed := false
	for _, path := range paths {
		if StringValue(values, path...) == value {
			continue
		}
		if values, err = withValue(values, value, path); err != nil {
			return fmt.Errorf("write the bootstrap values of %s: %w", release, err)
		}
		changed = true
	}
	if !changed {
		return nil
	}
	doc, err := encode(bootstrapHeader, values)
	if err != nil {
		return fmt.Errorf("write the bootstrap values of %s: %w", release, err)
	}
	return replaceFile(filepath.Join(BootstrapDir(valuesDir, id), release+".yaml"), doc)
}

// withValue returns a copy of values with value at path.
func withValue(values map[string]any, value string, path []string) (map[string]any, error) {
	out := maps.Clone(values)
	if len(path) == 1 {
		out[path[0]] = value
		return out, nil
	}
	var child map[string]any
	switch current := out[path[0]].(type) {
	case nil:
		child = map[string]any{}
	case map[string]any:
		child = current
	default:
		return nil, fmt.Errorf("%s is not a mapping", path[0])
	}
	child, err := withValue(child, value, path[1:])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path[0], err)
	}
	out[path[0]] = child
	return out, nil
}
