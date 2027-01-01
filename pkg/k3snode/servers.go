package k3snode

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

const (
	// TokenPath holds the token every server shares. Restoring an etcd snapshot needs it.
	TokenPath = k3sDir + "/cluster-token"
	// AllServersCiliumFile takes the place of the 03-cilium-apiserver.yaml the install script writes.
	AllServersCiliumFile = "03-cilium-all-servers.yaml"
	// minServers is the fewest that keep an etcd quorum when one stops.
	minServers = 3
)

// Servers make a node one of several k3s servers with embedded etcd, all of the cluster's nodes.
type Servers struct {
	NodeIP string   // this node's address the others reach, private if there is one
	IPs    []string // every server's, NodeIP included
	JoinIP string   // a running server to join; empty starts the cluster
	Token  string
}

func (s Servers) validate() error {
	var problems []error
	if len(s.IPs) < minServers || len(s.IPs)%2 == 0 {
		problems = append(problems, fmt.Errorf("%d servers: etcd needs an odd number, at least %d", len(s.IPs), minServers))
	}
	for i, ip := range s.IPs {
		if addr, err := netip.ParseAddr(ip); err != nil || !addr.Is4() {
			problems = append(problems, fmt.Errorf("server address %q is not an IPv4 address", ip))
		}
		if slices.Contains(s.IPs[:i], ip) {
			problems = append(problems, fmt.Errorf("server address %s is there twice", ip))
		}
	}
	if !slices.Contains(s.IPs, s.NodeIP) {
		problems = append(problems, fmt.Errorf("the node's address %q is not one of the servers'", s.NodeIP))
	}
	if s.JoinIP != "" && (s.JoinIP == s.NodeIP || !slices.Contains(s.IPs, s.JoinIP)) {
		problems = append(problems, fmt.Errorf("%q is not another server to join", s.JoinIP))
	}
	if s.Token == "" || strings.ContainsAny(s.Token, "\n\r ") {
		problems = append(problems, errors.New("the token must be one word"))
	}
	return errors.Join(problems...)
}

func (s Servers) replacements() []string {
	start := "cluster-init: true"
	if s.JoinIP != "" {
		start = "server: https://" + s.JoinIP + ":6443"
	}
	return []string{"@@TOKEN_PATH@@", TokenPath, "@@NODE_IP@@", s.NodeIP, "@@CLUSTER_START@@", start}
}
