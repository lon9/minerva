package preflight

import (
	"context"
	"fmt"
	"strings"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/pkg/clusterarch"
)

// machineProbe fails unless sudo needs no password, then prints the machine
// type and the OS name. It writes nothing.
const machineProbe = `sudo -n true && uname -m && (. /etc/os-release && echo "$PRETTY_NAME")`

// machineArch maps what `uname -m` prints to the names clusters use.
var machineArch = map[string]string{
	"x86_64":  clusterarch.AMD64,
	"aarch64": clusterarch.ARM64,
	"arm64":   clusterarch.ARM64,
}

// machines checks the nodes of a k3s cluster over SSH, which is all there is
// to look at before create. The OS is only reported: which ones create
// supports is not decided yet.
func (r *runner) machines() {
	for _, node := range r.cfg.Nodes {
		r.check("node "+node.Host, func(ctx context.Context) (string, error) {
			return r.machine(ctx, node)
		})
	}
}

func (r *runner) machine(ctx context.Context, node clusterconfig.Node) (string, error) {
	out, err := r.deps.SSH.Run(ctx, node, machineProbe)
	if err != nil {
		return "", fmt.Errorf("SSH and passwordless sudo are needed: %w", err)
	}
	machine, osName, _ := strings.Cut(strings.TrimSpace(out), "\n")
	arch, ok := machineArch[machine]
	if !ok {
		return "", fmt.Errorf("could not read a supported architecture: uname -m printed %q", machine)
	}
	if arch != r.cfg.Arch {
		return "", fmt.Errorf("the machine is %s, not %s", arch, r.cfg.Arch)
	}
	return fmt.Sprintf("SSH and sudo work, %s, %s", arch, strings.TrimSpace(osName)), nil
}
