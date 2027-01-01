package clusterconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LoadForCreate reads the file for `clusters create`. It checks only what create uses: the
// identity, the one node and the apiserver URL. The Platform, the secrets and the values directory
// are join's, so they need not be ready yet, and kubeconfigFile is where create writes the
// administrator's kubeconfig, so it need not exist (if it does, it must be private).
func LoadForCreate(path string) (Config, error) {
	cfg, err := decode(path)
	if err != nil {
		return Config{}, fmt.Errorf("cluster config %s: %w", path, err)
	}
	v := &validator{base: filepath.Dir(path)}
	v.identity(cfg)
	if cfg.Distribution != DistributionK3s {
		v.fail("distribution", "create is only for distribution %q", DistributionK3s)
	} else {
		cfg.Nodes = v.createNodes(cfg.Nodes)
	}
	cfg.KubeconfigFile = v.outputFile("kubeconfigFile", cfg.KubeconfigFile)
	if err := ValidateAPIServerURL(cfg.APIServerURL); err != nil {
		v.fail("apiServerURL", "%v", err)
	}
	if err := errors.Join(v.problems...); err != nil {
		return Config{}, fmt.Errorf("cluster config %s is invalid:\n%w", path, err)
	}
	return cfg, nil
}

// createNodes accepts one server and no agent: create sets up a single-server cluster, and the
// nodes that join it are not supported yet.
func (v *validator) createNodes(nodes []Node) []Node {
	resolved := v.nodes(nodes)
	if len(nodes) > 1 || (len(nodes) == 1 && nodes[0].Role == RoleAgent) {
		v.fail("nodes", "create sets up one server node; list exactly one with role %q", RoleServer)
	}
	return resolved
}

// outputFile is a file create writes: it may be missing if its directory is there, and if it is
// there it must be private, since it is a credential.
func (v *validator) outputFile(field, path string) string {
	if path == "" {
		v.fail(field, "is required")
		return path
	}
	resolved, err := v.resolve(path)
	if err != nil {
		v.fail(field, "%v", err)
		return path
	}
	if _, err := os.Stat(resolved); err == nil {
		return v.credentialFile(field, path)
	}
	if info, err := os.Stat(filepath.Dir(resolved)); err != nil || !info.IsDir() {
		v.fail(field, "the directory %s is not there", filepath.Dir(resolved))
	}
	return resolved
}
