package clusterconfig

import (
	"debug/elf"
	"fmt"
	"regexp"

	"github.com/lon9/minerva/pkg/clusterarch"
)

// NodeRole says which k3s service a node runs.
type NodeRole string

const (
	// RoleServer runs an apiserver (the k3s unit).
	RoleServer NodeRole = "server"
	// RoleAgent runs workloads only (the k3s-agent unit).
	RoleAgent NodeRole = "agent"
)

// Registry is a private image registry and the user its pull token is of.
type Registry struct {
	// Host is a host name with an optional port.
	Host     string `yaml:"host"`
	Username string `yaml:"username"`
}

// Both go into the nodes' registries.yaml.
var (
	registryHost     = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+(:[0-9]{1,5})?$`)
	registryUsername = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// programMachines are the ELF machines of the architectures a cluster can have.
var programMachines = map[elf.Machine]string{
	elf.EM_X86_64:  clusterarch.AMD64,
	elf.EM_AARCH64: clusterarch.ARM64,
}

func (v *validator) nodes(nodes []Node) []Node {
	if len(nodes) == 0 {
		v.fail("nodes", "distribution %q needs at least one node", DistributionK3s)
		return nil
	}
	resolved := make([]Node, len(nodes))
	listed := map[string]bool{}
	servers := 0
	for i, n := range nodes {
		field := fmt.Sprintf("nodes[%d].", i)
		switch {
		case n.Host == "":
			v.fail(field+"host", "is required")
		case listed[n.Host]:
			v.fail(field+"host", "%s is listed twice", n.Host)
		}
		listed[n.Host] = true
		if n.Role == "" {
			n.Role = RoleServer
		}
		switch n.Role {
		case RoleServer:
			servers++
		case RoleAgent:
		default:
			v.fail(field+"role", "%q must be %q or %q", n.Role, RoleServer, RoleAgent)
		}
		if n.SSHUser == "" {
			v.fail(field+"sshUser", "is required")
		}
		n.SSHKeyFile = v.credentialFile(field+"sshKeyFile", n.SSHKeyFile)
		resolved[i] = n
	}
	if servers == 0 {
		v.fail("nodes", "need at least one node with role %q", RoleServer)
	}
	return resolved
}

// nodeAccess checks what join puts on the nodes of a k3s cluster and where
// they are to connect to. For an existing cluster that is the operator's work,
// so the settings are refused rather than ignored. It returns the resolved
// credentialProviderFile.
func (v *validator) nodeAccess(c Config) string {
	switch c.Distribution {
	case DistributionK3s:
		if err := ValidateAPIServerURL(c.Platform.APIServerURL); err != nil {
			v.fail("platform.apiServerURL", "%v", err)
		}
		v.registry(c.Registry, c.Secrets.RegistryPullToken != "")
		return v.program("credentialProviderFile", c.CredentialProviderFile, c.Arch)
	case DistributionExisting:
		for field, set := range map[string]bool{
			"platform.apiServerURL":  c.Platform.APIServerURL != "",
			"credentialProviderFile": c.CredentialProviderFile != "",
			"registry":               c.Registry != Registry{},
		} {
			if set {
				v.fail(field, "is only for distribution %q", DistributionK3s)
			}
		}
	}
	return c.CredentialProviderFile
}

func (v *validator) registry(r Registry, hasToken bool) {
	if !hasToken {
		if r != (Registry{}) {
			v.fail("registry", "is only for use with secrets.registryPullToken")
		}
		return
	}
	if !registryHost.MatchString(r.Host) {
		v.fail("registry.host", "%q must be the host of the registry, such as ghcr.io", r.Host)
	}
	if !registryUsername.MatchString(r.Username) {
		v.fail("registry.username", "%q must be the user the pull token is of", r.Username)
	}
}

// program checks a Linux executable built for the nodes' architecture. It
// cannot tell which version of the program it is.
func (v *validator) program(field, path, arch string) string {
	resolved, info, ok := v.stat(field, path)
	if !ok {
		return resolved
	}
	if !info.Mode().IsRegular() {
		v.fail(field, "%s is not a regular file", resolved)
		return resolved
	}
	file, err := elf.Open(resolved)
	if err != nil {
		v.fail(field, "%s is not a Linux executable: %v", resolved, err)
		return resolved
	}
	defer file.Close()
	executable := file.Type == elf.ET_EXEC || file.Type == elf.ET_DYN
	switch built, known := programMachines[file.Machine]; {
	case !executable || !known:
		v.fail(field, "%s is not a Linux executable for amd64 or arm64", resolved)
	case built != arch:
		v.fail(field, "%s is built for %s, and the cluster is %s", resolved, built, arch)
	}
	return resolved
}
