// Package k3snode holds what a k3s server of ours is made of: the files k3s reads, and the script
// that installs gVisor and k3s. The Vultr test environment's cloud-init (deploy/infra/vultr) reads the
// same files from files/, and `minerva-operator clusters create` embeds them, so the two cannot
// drift apart.
package k3snode

import (
	"embed"
	"errors"
	"fmt"
	"strings"
)

//go:embed files
var content embed.FS

// Params are what differs between clusters and nodes.
type Params struct {
	NodeName      string
	APIHost       string // a name or address the apiserver's certificate must cover
	ClusterID     string
	CiliumVersion string
	// Workload gives the cluster its own ServiceAccount issuer, so (issuer, subject) bindings do
	// not collide (ADR-0097). The Platform keeps the default.
	Workload bool
	// Servers is set for a cluster of several servers, nil for a single one.
	Servers *Servers
}

// File is one file to write on the node.
type File struct {
	Path    string
	Mode    string // octal, as chmod takes it
	Content []byte
}

const (
	k3sDir       = "/etc/rancher/k3s"
	manifestsDir = "/var/lib/rancher/k3s/server/manifests"
)

func read(name string) string {
	raw, err := content.ReadFile("files/" + name)
	if err != nil {
		panic(fmt.Sprintf("k3snode: embedded file %s: %v", name, err))
	}
	return string(raw)
}

// InstallScript installs gVisor and k3s. See the script for its environment.
func InstallScript() []byte { return []byte(read("install.sh")) }

// Files are the files of a k3s server, to be written before the install script runs.
func Files(p Params) ([]File, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	apiHosts := p.APIHost
	var servers []string
	if p.Servers != nil {
		// The certificate covers every server's address, so any of them can be asked.
		apiHosts = strings.Join(append([]string{p.APIHost}, p.Servers.IPs...), "\n  - ")
		servers = p.Servers.replacements()
	}
	replacer := strings.NewReplacer(append([]string{
		"@@NODE_NAME@@", p.NodeName, "@@API_HOST@@", apiHosts,
		"@@CLUSTER_ID@@", p.ClusterID, "@@CILIUM_VERSION@@", p.CiliumVersion}, servers...)...)
	render := func(name string) []byte { return []byte(replacer.Replace(read(name))) }

	config := render("k3s-config.yaml")
	if p.Workload {
		// The apiserver's argument list must stay the last key: wire.sh and `clusters join`
		// append to it.
		config = append(config, render("k3s-config-workload-issuer.yaml")...)
	}
	if p.Servers != nil {
		config = append(render("k3s-config-servers.yaml"), config...)
	}
	files := []File{
		{Path: "/etc/sysctl.d/90-minerva.conf", Mode: "0644", Content: render("sysctl.conf")},
		{Path: k3sDir + "/config.yaml", Mode: "0600", Content: config},
		// k3s on containerd 2.x reads config-v3.toml.tmpl.
		{Path: "/var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.tmpl", Mode: "0644", Content: render("containerd-config-v3.toml.tmpl")},
		{Path: manifestsDir + "/00-runtimeclass-gvisor.yaml", Mode: "0644", Content: render("runtimeclass-gvisor.yaml")},
		{Path: manifestsDir + "/01-cilium.yaml", Mode: "0644", Content: render("cilium.yaml")},
		{Path: manifestsDir + "/02-oidc-discovery-anonymous.yaml", Mode: "0644", Content: render("oidc-discovery-anonymous.yaml")},
	}
	if p.Servers != nil {
		files = append(files,
			File{Path: TokenPath, Mode: "0600", Content: []byte(p.Servers.Token + "\n")},
			File{Path: manifestsDir + "/" + AllServersCiliumFile, Mode: "0644", Content: render("cilium-all-servers.yaml")})
	}
	return files, nil
}

func (p Params) validate() error {
	var problems []error
	for name, value := range map[string]string{
		"NodeName": p.NodeName, "APIHost": p.APIHost, "ClusterID": p.ClusterID, "CiliumVersion": p.CiliumVersion,
	} {
		switch {
		case value == "":
			problems = append(problems, fmt.Errorf("%s is empty", name))
		case strings.ContainsAny(value, "\n\r@\"' "):
			problems = append(problems, fmt.Errorf("%s has a character that does not belong in a name or version", name))
		}
	}
	if p.Servers != nil {
		if p.Workload {
			problems = append(problems, errors.New("a workload cluster of several servers is not supported"))
		}
		problems = append(problems, p.Servers.validate())
	}
	return errors.Join(problems...)
}

// The versions of what create installs. They are the dev cluster's (deploy/dev/cluster/versions.env,
// ADR-0089) and the Vultr environment's (deploy/infra/vultr/variables.tf); a test keeps them equal.
const (
	K3sVersion    = "v1.37.0+k3s1"
	CiliumVersion = "1.20.2"
	GVisorRelease = "20260921.0"
)
