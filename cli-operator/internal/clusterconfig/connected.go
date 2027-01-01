package clusterconfig

import (
	"errors"
	"fmt"
	"path/filepath"
)

// Connected is what join uses of a cluster joined before, to update its
// orchestrator. It is read from the same file as Config.
type Connected struct {
	ID             string
	Arch           string
	Domain         string
	Distribution   Distribution
	KubeconfigFile string
	APIServerURL   string
	// PublicAddresses are those of this cluster's nodes.
	PublicAddresses PublicAddresses
	ValuesDir       string
}

// Connected is the part of c that join uses once the cluster is joined.
func (c Config) Connected() Connected {
	return Connected{
		ID: c.ID, Arch: c.Arch, Domain: c.Domain, Distribution: c.Distribution, KubeconfigFile: c.KubeconfigFile,
		APIServerURL: c.APIServerURL, PublicAddresses: c.PublicAddresses, ValuesDir: c.ValuesDir,
	}
}

// LoadConnected reads the file at path as Load does, but checks only what
// Connected holds. The rest, such as the secrets of a join of its own, may be
// missing or not resolve on this machine. A misspelled key is still an error.
func LoadConnected(path string) (Connected, error) {
	cfg, err := decode(path)
	if err != nil {
		return Connected{}, fmt.Errorf("cluster config %s: %w", path, err)
	}
	v := &validator{base: filepath.Dir(path)}
	cfg = v.connected(cfg)
	if err := errors.Join(v.problems...); err != nil {
		return Connected{}, fmt.Errorf("cluster config %s is invalid:\n%w", path, err)
	}
	return cfg.Connected(), nil
}

func (v *validator) connected(c Config) Config {
	v.identity(c)
	if err := c.Distribution.Validate(); err != nil {
		v.fail("distribution", "%v", err)
	}
	c.KubeconfigFile = v.credentialFile("kubeconfigFile", c.KubeconfigFile)
	if err := ValidateAPIServerURL(c.APIServerURL); err != nil {
		v.fail("apiServerURL", "%v", err)
	}
	v.addresses("publicAddresses", c.PublicAddresses)
	c.ValuesDir = v.directory("valuesDir", c.ValuesDir)
	return c
}
