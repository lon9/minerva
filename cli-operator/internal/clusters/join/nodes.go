package join

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/pkg/clusterarch"
)

// NodeShell runs a command on a node over SSH, giving it stdin if that is not
// nil. Its errors hold what the command wrote to standard error. Whatever is
// secret goes through stdin: a command line is seen by every user of a node.
type NodeShell interface {
	RunInput(ctx context.Context, node clusterconfig.Node, command string, stdin io.Reader) (string, error)
}

// nodeUnits are the systemd units k3s runs as.
var nodeUnits = map[clusterconfig.NodeRole]string{
	clusterconfig.RoleServer: "k3s",
	clusterconfig.RoleAgent:  "k3s-agent",
}

// machineArch maps what `uname -m` prints to the names clusters use.
var machineArch = map[string]string{"x86_64": clusterarch.AMD64, "aarch64": clusterarch.ARM64, "arm64": clusterarch.ARM64}

// nodesInOrder are the servers, then the agents, which connect to them.
func (r *run) nodesInOrder() []clusterconfig.Node {
	ordered := slices.Clone(r.cfg.Nodes)
	slices.SortStableFunc(ordered, func(a, b clusterconfig.Node) int {
		return strings.Compare(string(b.Role), string(a.Role))
	})
	return ordered
}

// onNode runs one command on a node, within the time join waits for anything.
func (r *run) onNode(ctx context.Context, node clusterconfig.Node, command string, stdin io.Reader) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.WaitTimeout)
	defer cancel()
	return r.deps.SSH.RunInput(ctx, node, command, stdin)
}

// guardNodes looks at the nodes of a k3s cluster, which join configures over
// SSH: that they are all listed and run k3s in the role given, and that join
// would overwrite no setting of the operator's. It reads only.
func (r *run) guardNodes(ctx context.Context) (string, error) {
	if r.cfg.Distribution != clusterconfig.DistributionK3s {
		return "the nodes are the operator's to configure", nil
	}
	if r.target == nil {
		return "", errors.New("not checked: the cluster could not be reached")
	}
	nodes, err := r.target.List(ctx, "v1", "Node", "")
	if err != nil {
		return "", fmt.Errorf("list the cluster's nodes: %w", err)
	}
	var problems []error
	// A node left out would pull no private or tenant image. Their names in
	// the cluster need not be the hosts SSH reaches, so only the number tells.
	if len(nodes) != len(r.cfg.Nodes) {
		problems = append(problems, fmt.Errorf("the cluster has %d node(s) and the config file lists %d: list every node",
			len(nodes), len(r.cfg.Nodes)))
	}
	program, err := os.ReadFile(r.cfg.CredentialProviderFile)
	if err != nil {
		problems = append(problems, fmt.Errorf("credentialProviderFile: %w", err))
	}
	r.providerBytes = program
	for _, node := range r.nodesInOrder() {
		if err := r.checkNode(ctx, node); err != nil {
			problems = append(problems, fmt.Errorf("node %s: %w", node.Host, err))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d node(s) are ready to be configured", len(r.cfg.Nodes)), nil
}

func (r *run) checkNode(ctx context.Context, node clusterconfig.Node) error {
	unit := nodeUnits[node.Role]
	// is-active fails for a unit that is not running, after saying so.
	out, err := r.onNode(ctx, node, "sudo -n true && uname -m && { systemctl is-active "+unit+" || true; }", nil)
	if err != nil {
		return fmt.Errorf("SSH and passwordless sudo are needed: %w", err)
	}
	machine, state, _ := strings.Cut(strings.TrimSpace(out), "\n")
	got, known := machineArch[machine]
	if !known {
		return fmt.Errorf("could not read a supported architecture: uname -m printed %q", machine)
	}
	if got != r.cfg.Arch {
		return fmt.Errorf("the machine is %s, and the cluster is %s", got, r.cfg.Arch)
	}
	if strings.TrimSpace(state) != "active" {
		return fmt.Errorf("the unit %s is not active: is the node's role %q right, and k3s running?", unit, node.Role)
	}
	var problems []error
	if node.Role == clusterconfig.RoleServer {
		_, err := r.trustAlreadySet(ctx, node)
		problems = append(problems, err)
	}
	if r.cfg.Secrets.RegistryPullToken != "" {
		want, err := registriesConfig(r.cfg.Registry.Host, r.cfg.Registry.Username, r.secrets.registryPullToken)
		problems = append(problems, err, r.notTheOperators(ctx, node, want))
	}
	want, err := credentialProviderConfig(r.cfg.Platform.Domain)
	problems = append(problems, err, r.notTheOperators(ctx, node, want))
	return errors.Join(problems...)
}

// notTheOperators refuses to overwrite a file that join did not write and that
// says something else. The file may hold credentials, so it is not quoted.
func (r *run) notTheOperators(ctx context.Context, node clusterconfig.Node, want nodeFile) error {
	have, err := r.onNode(ctx, node, "sudo sh -c 'if [ -e "+want.path+" ]; then cat "+want.path+"; fi'", nil)
	if err != nil {
		return fmt.Errorf("read %s: %w", want.path, err)
	}
	if have == "" || strings.HasPrefix(have, managedHeader) || have == string(want.content) {
		return nil
	}
	return fmt.Errorf("%s was not written by join and would be overwritten: move it away, or use distribution existing", want.path)
}

const fileMarker = "\n#minerva-file "

// trustAlreadySet reads what a server's apiserver is told, by the command line
// of k3s and by its files, and says whether join's argument is there without
// its drop-in.
func (r *run) trustAlreadySet(ctx context.Context, node clusterconfig.Node) (bool, error) {
	byCommandLine, lineErr := r.commandLineSets(ctx, node)
	byFiles, filesErr := r.filesSet(ctx, node)
	return byCommandLine || byFiles, errors.Join(lineErr, filesErr)
}

// unitEnvironmentFiles are those k3s' installer has the unit load.
const unitEnvironmentFiles = "/etc/systemd/system/k3s.service.env /etc/default/k3s /etc/sysconfig/k3s"

func (r *run) commandLineSets(ctx context.Context, node clusterconfig.Node) (bool, error) {
	unit := nodeUnits[node.Role]
	execStart, err := r.onNode(ctx, node, "sudo systemctl show -p ExecStart --value "+unit, nil)
	if err != nil {
		return false, fmt.Errorf("read the command line of the unit %s: %w", unit, err)
	}
	set, argumentsErr := commandLineTrust(unit, execStart)
	// Counted on the node: the files hold the cluster's token.
	count, err := r.onNode(ctx, node, "sudo sh -c 'cat "+unitEnvironmentFiles+" 2>/dev/null | grep -c ^K3S_CONFIG_FILE= || true'", nil)
	if err != nil {
		return false, fmt.Errorf("read the environment of the unit %s: %w", unit, err)
	}
	if strings.TrimSpace(count) != "0" {
		argumentsErr = errors.Join(argumentsErr, fmt.Errorf("the environment of the unit %s sets K3S_CONFIG_FILE, "+
			"so k3s reads other files than join looks at", unit))
	}
	return set, argumentsErr
}

// filesSet reads the server's k3s settings files (apiserverTrust).
func (r *run) filesSet(ctx context.Context, node clusterconfig.Node) (bool, error) {
	out, err := r.onNode(ctx, node, "sudo sh -c 'for f in "+k3sConfigFile+" "+k3sDropInDir+"/*.yaml; do "+
		`if [ -f "$f" ]; then printf "\n#minerva-file %s\n" "$f"; cat "$f"; fi; done'`, nil)
	if err != nil {
		return false, fmt.Errorf("read the k3s settings: %w", err)
	}
	var documents []k3sConfigDocument
	for _, part := range strings.Split(out, fileMarker)[1:] {
		name, content, _ := strings.Cut(part, "\n")
		documents = append(documents, k3sConfigDocument{path: knownPath(name), content: []byte(content)})
	}
	return apiserverTrust(documents)
}

// knownPath is the path join asked for, whatever directory it was found under.
func knownPath(name string) string {
	if path.Base(path.Dir(name)) == path.Base(k3sDropInDir) {
		return k3sDropInDir + "/" + path.Base(name)
	}
	return k3sDir + "/" + path.Base(name)
}

// trust makes the apiserver of a k3s cluster trust the Platform's tokens, and
// gives its nodes access to our images and the tenants'. For an existing
// cluster that is the operator's work, and the guards have seen it done.
func (r *run) trust(ctx context.Context) (string, error) {
	if r.cfg.Distribution != clusterconfig.DistributionK3s {
		return "nothing to change: guard.preflight saw the cluster accept the Platform's token", nil
	}
	trustFile, err := r.platformTrust(ctx)
	if err != nil {
		return "", err
	}
	restarted := 0
	for _, node := range r.nodesInOrder() {
		changed, err := r.configureNode(ctx, node, trustFile)
		if err != nil {
			return "", fmt.Errorf("node %s: %w", node.Host, err)
		}
		if changed {
			restarted++
		}
	}
	// The kubelet may ask for the pull audience only if the node is allowed
	// to. A server that just restarted may not answer yet.
	if err := r.retry(ctx, func(ctx context.Context) error { return apply(ctx, r.target, fieldManager, pullAudienceRBAC()...) }); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d node(s) are configured, %d of them restarted now", len(r.cfg.Nodes), restarted), nil
}

// platformTrust is the authentication configuration of the cluster's apiserver.
func (r *run) platformTrust(ctx context.Context) (nodeFile, error) {
	issuer, err := r.platform.Issuer(ctx)
	if err != nil {
		return nodeFile{}, fmt.Errorf("read the Platform's issuer: %w", err)
	}
	ca, err := r.platformRootCA(ctx)
	if err != nil {
		return nodeFile{}, err
	}
	if ca == "" {
		return nodeFile{}, errors.New("the Platform publishes no CA for its apiserver")
	}
	return authenticationFile(issuer, r.cfg.Platform.APIServerURL+"/.well-known/openid-configuration", ca,
		r.opts.AudiencePrefix+"-"+r.cfg.ID)
}

// nodeFiles are what a node must have.
func (r *run) nodeFiles(ctx context.Context, node clusterconfig.Node, trustFile nodeFile) ([]nodeFile, error) {
	var files []nodeFile
	if node.Role == clusterconfig.RoleServer {
		files = append(files, trustFile)
		set, err := r.trustAlreadySet(ctx, node)
		if err != nil {
			return nil, err
		}
		if !set {
			dropIn, err := trustDropInFile()
			if err != nil {
				return nil, err
			}
			files = append(files, dropIn)
		}
	}
	provider, err := credentialProviderConfig(r.cfg.Platform.Domain)
	if err != nil {
		return nil, err
	}
	files = append(files, nodeFile{path: providerProgram, mode: "755", content: r.providerBytes}, provider,
		cacheMirrorFile(r.cfg.Platform.Domain))
	if r.cfg.Secrets.RegistryPullToken != "" {
		registries, err := registriesConfig(r.cfg.Registry.Host, r.cfg.Registry.Username, r.secrets.registryPullToken)
		if err != nil {
			return nil, err
		}
		files = append(files, registries)
	}
	return files, nil
}

// configureNode writes a node's files and restarts its k3s, unless it runs
// with them already.
func (r *run) configureNode(ctx context.Context, node clusterconfig.Node, trustFile nodeFile) (restarted bool, err error) {
	files, err := r.nodeFiles(ctx, node, trustFile)
	if err != nil {
		return false, err
	}
	digest := filesDigest(files)
	current, err := r.runsWith(ctx, node, files, digest)
	if err != nil || current {
		return false, err
	}
	// Until the restart succeeds, the node runs with none of this.
	if _, err := r.onNode(ctx, node, "sudo rm -f "+appliedFile, nil); err != nil {
		return false, fmt.Errorf("remove %s: %w", appliedFile, err)
	}
	for _, file := range files {
		if err := r.writeNodeFile(ctx, node, file); err != nil {
			return false, err
		}
	}
	unit := nodeUnits[node.Role]
	r.logf("%s: restarting %s", node.Host, unit)
	if _, err := r.onNode(ctx, node, "sudo systemctl restart "+unit, nil); err != nil {
		return false, fmt.Errorf("restart %s: %w; see `journalctl -u %s` on the node", unit, err, unit)
	}
	ready := "systemctl is-active " + unit
	if node.Role == clusterconfig.RoleServer {
		ready = "sudo k3s kubectl get --raw /readyz"
	}
	err = r.retry(ctx, func(ctx context.Context) error {
		_, err := r.onNode(ctx, node, ready, nil)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("%s is not ready after its restart: %w", unit, err)
	}
	return true, r.writeNodeFile(ctx, node, nodeFile{path: appliedFile, mode: "600", content: []byte(digest + "\n")})
}

// runsWith says whether the node holds exactly these files and has restarted
// with them.
func (r *run) runsWith(ctx context.Context, node clusterconfig.Node, files []nodeFile, digest string) (bool, error) {
	applied, err := r.onNode(ctx, node, "sudo sh -c 'if [ -e "+appliedFile+" ]; then cat "+appliedFile+"; fi'", nil)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", appliedFile, err)
	}
	if strings.TrimSpace(applied) != digest {
		return false, nil
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.path
	}
	// A missing file is not an error here: it is one to write.
	sums, err := r.onNode(ctx, node, "sudo sh -c 'sha256sum -- "+strings.Join(paths, " ")+" 2>/dev/null || true'", nil)
	if err != nil {
		return false, fmt.Errorf("compare the node's files: %w", err)
	}
	have := map[string]bool{}
	for line := range strings.Lines(sums) {
		sum, _, _ := strings.Cut(line, " ")
		have[sum] = true
	}
	return !slices.ContainsFunc(files, func(f nodeFile) bool { return !have[sha256Hex(f.content)] }), nil
}

// writeNodeFile replaces the file in one step, so that nothing reads half of
// it and a program that runs can be replaced.
func (r *run) writeNodeFile(ctx context.Context, node clusterconfig.Node, file nodeFile) error {
	partial := file.path + ".tmp"
	command := fmt.Sprintf("sudo sh -c 'umask 077; mkdir -p %s && cat > %s && chmod %s %s && mv %s %s'",
		path.Dir(file.path), partial, file.mode, partial, partial, file.path)
	if _, err := r.onNode(ctx, node, command, bytes.NewReader(file.content)); err != nil {
		return fmt.Errorf("write %s: %w", file.path, err)
	}
	return nil
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func filesDigest(files []nodeFile) string {
	digest := sha256.New()
	for _, f := range files {
		fmt.Fprintf(digest, "%s %s %s\n", f.path, f.mode, sha256Hex(f.content))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// pullAudienceRBAC lets the nodes ask for tokens of the pull audience.
func pullAudienceRBAC() []*unstructured.Unstructured {
	const name = "minerva:node-pull-token-audience"
	role := object("rbac.authorization.k8s.io/v1", "ClusterRole", "", name)
	role.Object["rules"] = []any{map[string]any{"apiGroups": []any{""}, "resources": []any{pullAudience},
		"verbs": []any{"request-serviceaccounts-token-audience"}}}
	binding := object("rbac.authorization.k8s.io/v1", "ClusterRoleBinding", "", name)
	binding.Object["roleRef"] = map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": name}
	binding.Object["subjects"] = []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:nodes"}}
	return []*unstructured.Unstructured{role, binding}
}
