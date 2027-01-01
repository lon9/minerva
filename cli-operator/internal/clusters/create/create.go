// Package create sets up the machine of a new workload cluster over SSH: k3s with Cilium and gVisor,
// as the OCI test environment's cloud-init does (ADR-0147 section 3, design
// docs/design/cluster-autoscaling-design.md 6.1). It looks at the machine's actual state, never at
// a record of its own, so that a run that stopped is finished by running it again from anywhere.
// It writes the administrator's kubeconfig, which `clusters join` then uses.
package create

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/clusterarch"
	"github.com/lon9/minerva/pkg/k3snode"
)

// Shell runs a command on a node over SSH, giving it stdin if that is not nil. Whatever is secret
// goes through stdin: a command line is seen by every user of a node.
type Shell interface {
	RunInput(ctx context.Context, node clusterconfig.Node, command string, stdin io.Reader) (string, error)
}

// Deps are the ways to reach the machine.
type Deps struct {
	SSH Shell
	// Log gets progress; nil discards it.
	Log io.Writer
}

// Options are the versions to install and how long to wait for the cluster.
type Options struct {
	// The k3snode defaults are used for versions left empty.
	K3sVersion, CiliumVersion, GVisorRelease string
	// WaitTimeout is how long to wait for the node to be Ready, and PollInterval how often to ask.
	WaitTimeout, PollInterval time.Duration
}

// Result is every check of one run, in order.
type Result struct{ Checks preflight.Report }

// Err names the failed checks, or is nil.
func (r Result) Err() error {
	if err := r.Checks.Err(); err != nil {
		return errors.New(strings.Replace(err.Error(), "preflight:", "create:", 1))
	}
	return nil
}

const (
	installPath    = "/usr/local/sbin/minerva-k3s-install"
	k3sKubeconfig  = "/etc/rancher/k3s/k3s.yaml"
	defaultTimeout = 10 * time.Minute
	defaultPoll    = 5 * time.Second
	unit           = "k3s"
)

type run struct {
	cfg   clusterconfig.Config
	opts  Options
	deps  Deps
	node  clusterconfig.Node
	files []k3snode.File
	// wasActive is whether k3s ran when create looked.
	wasActive bool
	result    Result
}

// Run sets up the cluster's one server node. Before changing anything it checks the machine, the
// settings already on it and the kubeconfig file, and stops at the first of them that fails.
func Run(ctx context.Context, cfg clusterconfig.Config, opts Options, deps Deps) Result {
	r := &run{cfg: cfg, opts: withDefaults(opts), deps: deps}
	if deps.Log == nil {
		r.deps.Log = io.Discard
	}
	if len(cfg.Nodes) != 1 {
		r.fail("config", errors.New("create sets up one server node"))
		return r.result
	}
	r.node = cfg.Nodes[0]
	host, err := apiHost(cfg.APIServerURL)
	if err != nil {
		r.fail("config", err)
		return r.result
	}
	r.files, err = k3snode.Files(k3snode.Params{NodeName: "minerva-" + cfg.ID, APIHost: host, ClusterID: cfg.ID,
		CiliumVersion: r.opts.CiliumVersion, Workload: true})
	if err != nil {
		r.fail("config", err)
		return r.result
	}
	for _, step := range []struct {
		name string
		do   func(context.Context) (string, error)
	}{
		{"machine", r.guardMachine},
		{"k3s", r.guardSettings},
		{"kubeconfig", r.guardKubeconfig},
	} {
		if !r.check(ctx, step.name, step.do) {
			// What the later guards would say may depend on this one.
			if step.name == "machine" {
				return r.result
			}
		}
	}
	if r.result.Err() != nil {
		return r.result
	}
	for _, step := range []struct {
		name string
		do   func(context.Context) (string, error)
	}{
		{"install", r.install},
		{"node is ready", r.waitReady},
		{"write kubeconfig", r.writeKubeconfig},
	} {
		if !r.check(ctx, step.name, step.do) {
			break
		}
	}
	return r.result
}

func withDefaults(o Options) Options {
	for target, def := range map[*string]string{&o.K3sVersion: k3snode.K3sVersion,
		&o.CiliumVersion: k3snode.CiliumVersion, &o.GVisorRelease: k3snode.GVisorRelease} {
		if *target == "" {
			*target = def
		}
	}
	if o.WaitTimeout == 0 {
		o.WaitTimeout = defaultTimeout
	}
	if o.PollInterval == 0 {
		o.PollInterval = defaultPoll
	}
	return o
}

func apiHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("apiServerURL %q has no host", raw)
	}
	return u.Hostname(), nil
}

func (r *run) check(ctx context.Context, name string, do func(context.Context) (string, error)) bool {
	fmt.Fprintf(r.deps.Log, "create: %s\n", name)
	detail, err := do(ctx)
	if err != nil {
		r.fail(name, err)
		return false
	}
	r.result.Checks = append(r.result.Checks, preflight.Check{Name: name, Status: preflight.StatusPass, Detail: detail})
	return true
}

func (r *run) fail(name string, err error) {
	r.result.Checks = append(r.result.Checks, preflight.Check{Name: name, Status: preflight.StatusFail, Detail: err.Error()})
}

func (r *run) sh(ctx context.Context, command string, stdin io.Reader) (string, error) {
	return r.deps.SSH.RunInput(ctx, r.node, command, stdin)
}

var machineArch = map[string]string{"x86_64": clusterarch.AMD64, "aarch64": clusterarch.ARM64, "arm64": clusterarch.ARM64}

// guardMachine reads only: that SSH and passwordless sudo work, that the machine is the cluster's
// architecture, and that it is a Debian or Ubuntu, which the install script's apt needs.
func (r *run) guardMachine(ctx context.Context) (string, error) {
	out, err := r.sh(ctx, "sudo -n true && uname -m", nil)
	if err != nil {
		return "", fmt.Errorf("SSH and passwordless sudo are needed: %w", err)
	}
	arch, ok := machineArch[strings.TrimSpace(out)]
	if !ok {
		return "", fmt.Errorf("could not read a supported architecture: uname -m printed %q", strings.TrimSpace(out))
	}
	if arch != r.cfg.Arch {
		return "", fmt.Errorf("the machine is %s, and the cluster is %s", arch, r.cfg.Arch)
	}
	out, err = r.sh(ctx, "[ -f /etc/debian_version ] && echo debian || echo other", nil)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) != "debian" {
		return "", errors.New("the machine is not a Debian or Ubuntu: the install script uses apt")
	}
	// An active ufw drops the Pods' traffic, so every later check passes on a broken cluster. The
	// machine's firewall is the operator's: create names it and changes nothing.
	out, err = r.sh(ctx, "if command -v ufw >/dev/null; then sudo ufw status; fi", nil)
	if err != nil {
		return "", err
	}
	if strings.Contains(out, "Status: active") {
		return "", errors.New("ufw is active on the machine and would drop the Pods' traffic: " +
			"filter the machine outside it (cloud firewall or security group), then run `sudo ufw disable`")
	}
	return "SSH and sudo work, " + arch + ", Debian or Ubuntu", nil
}

// settingsState is what the node already has of what create writes.
type settingsState struct{ missing, differing []string }

// guardSettings refuses a node that has settings of the operator's: a file at one of create's paths
// with other content (it may hold the cluster's token, so it is named and never quoted), or k3s
// running with files that are not what create would write.
func (r *run) guardSettings(ctx context.Context) (string, error) {
	var state settingsState
	for _, file := range r.files {
		have, err := r.read(ctx, file.Path)
		if err != nil {
			return "", err
		}
		switch {
		case have == "":
			state.missing = append(state.missing, file.Path)
		case have != string(file.Content):
			state.differing = append(state.differing, file.Path)
		}
	}
	active, err := r.active(ctx)
	if err != nil {
		return "", err
	}
	r.wasActive = active
	switch {
	case len(state.differing) > 0:
		return "", fmt.Errorf("k3s: %s has other content than create writes and would be overwritten: move it away, or use distribution existing",
			strings.Join(state.differing, ", "))
	case active && len(state.missing) > 0:
		return "", fmt.Errorf("k3s is running without %s: it was not set up by create, so create leaves it alone", strings.Join(state.missing, ", "))
	case active:
		return "k3s runs with the files create writes", nil
	}
	return "k3s is not running yet", nil
}

func (r *run) read(ctx context.Context, path string) (string, error) {
	out, err := r.sh(ctx, "sudo sh -c 'if [ -e "+path+" ]; then cat "+path+"; fi'", nil)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return out, nil
}

func (r *run) active(ctx context.Context) (bool, error) {
	// is-active fails for a unit that is not running, after saying so.
	out, err := r.sh(ctx, "systemctl is-active "+unit+" || true", nil)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "active", nil
}

// guardKubeconfig refuses a kubeconfig that is there while the node is not set up: it cannot be
// this cluster's. Once k3s runs, writeKubeconfig compares it with the node's.
func (r *run) guardKubeconfig(context.Context) (string, error) {
	_, err := os.Stat(r.cfg.KubeconfigFile)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "create writes " + r.cfg.KubeconfigFile, nil
	case err != nil:
		return "", err
	case !r.wasActive:
		return "", fmt.Errorf("%s is there and the cluster is not set up yet, so it is another cluster's: move it away", r.cfg.KubeconfigFile)
	}
	return r.cfg.KubeconfigFile + " is there and is compared with the node's once it is ready", nil
}

// install writes the files that are missing and runs the install script, unless k3s runs already.
func (r *run) install(ctx context.Context) (string, error) {
	if r.wasActive {
		return "k3s runs already", nil
	}
	for _, file := range r.files {
		if err := r.write(ctx, file.Path, file.Mode, file.Content); err != nil {
			return "", err
		}
	}
	if err := r.write(ctx, installPath, "0700", k3snode.InstallScript()); err != nil {
		return "", err
	}
	// The script takes a while, so it runs within the time create waits for anything.
	ctx, cancel := context.WithTimeout(ctx, r.opts.WaitTimeout)
	defer cancel()
	command := fmt.Sprintf("sudo env K3S_VERSION='%s' GVISOR_RELEASE='%s' %s </dev/null", r.opts.K3sVersion, r.opts.GVisorRelease, installPath)
	if _, err := r.sh(ctx, command, nil); err != nil {
		return "", fmt.Errorf("install k3s %s and gVisor %s: %w", r.opts.K3sVersion, r.opts.GVisorRelease, err)
	}
	return fmt.Sprintf("installed k3s %s, Cilium %s, gVisor %s", r.opts.K3sVersion, r.opts.CiliumVersion, r.opts.GVisorRelease), nil
}

// write puts a file on the node with its mode already restricted: the content comes through stdin.
func (r *run) write(ctx context.Context, path, mode string, content []byte) error {
	command := fmt.Sprintf("sudo sh -c 'umask 077; mkdir -p %s && cat > %s && chmod %s %s'", filepath.Dir(path), path, mode, path)
	if _, err := r.sh(ctx, command, strings.NewReader(string(content))); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// waitReady waits for the node to be Ready, which needs Cilium, and for the gvisor RuntimeClass.
func (r *run) waitReady(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.WaitTimeout)
	defer cancel()
	var last error
	for {
		last = r.ready(ctx)
		if last == nil {
			return "the node is Ready and the RuntimeClass gvisor exists", nil
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("not ready after %s: %w", r.opts.WaitTimeout, last)
		case <-time.After(r.opts.PollInterval):
		}
	}
}

func (r *run) ready(ctx context.Context) error {
	out, err := r.sh(ctx, "sudo k3s kubectl get nodes --no-headers", nil)
	if err != nil {
		return err
	}
	fields := strings.Fields(out)
	if len(fields) < 2 || fields[1] != "Ready" || strings.Count(strings.TrimSpace(out), "\n") > 0 {
		return errors.New("the node is not Ready, or there is not exactly one")
	}
	if _, err := r.sh(ctx, "sudo k3s kubectl get runtimeclass gvisor -o name", nil); err != nil {
		return err
	}
	return nil
}

// writeKubeconfig takes the administrator's kubeconfig from the node and points it at the URL the
// Platform uses. A file that is there must be the same; it is never replaced.
func (r *run) writeKubeconfig(ctx context.Context) (string, error) {
	raw, err := r.sh(ctx, "sudo cat "+k3sKubeconfig, nil)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", k3sKubeconfig, err)
	}
	want, err := withServer(raw, r.cfg.APIServerURL)
	if err != nil {
		return "", err
	}
	have, err := os.ReadFile(r.cfg.KubeconfigFile)
	switch {
	case err == nil && string(have) == want:
		return r.cfg.KubeconfigFile + " is the node's already", nil
	case err == nil:
		return "", fmt.Errorf("%s is there and is not this cluster's: move it away", r.cfg.KubeconfigFile)
	case !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	// O_EXCL: never over a file that appeared meanwhile; 0600 from the start, since it is a credential.
	file, err := os.OpenFile(r.cfg.KubeconfigFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := file.WriteString(want); err != nil {
		_ = file.Close()
		_ = os.Remove(r.cfg.KubeconfigFile)
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return "wrote " + r.cfg.KubeconfigFile + " for " + r.cfg.APIServerURL, nil
}
