package clustervalues

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// The values directory is the source of truth for what the Platform is
// configured with, and each join renders that for every cluster, possibly from
// another machine. What the registry does not hold of a cluster, such as its
// CA, its nodes' addresses and its tenants' domain, therefore lives in
// <valuesDir>/<id>/connection.yaml, and what concerns the Platform in
// <valuesDir>/platform/connection.yaml. None of it is secret, and helmfile
// reads neither file.

const (
	connectionFile = "connection.yaml"
	// platformDir is the Platform's directory of the values directory; no
	// cluster may take its name (clusterconfig.ValidateID).
	platformDir = "platform"
	// BundledClusterID is the Platform's own cluster, which is never joined.
	BundledClusterID = "default"
	connectionHeader = "# Written by minerva-operator clusters. Holds no secret.\n"
)

// publicPorts are what tenants reach on the nodes of the Platform and of a
// workload cluster; the Platform's also serve the tenant NATS unless a cluster
// of its own does.
var publicPorts = []int{80, 443}

// Connection is how the Platform reaches one workload cluster, where the
// cluster's nodes are, and what else its generated values depend on: a change
// of anybody's addresses means rendering every cluster again.
type Connection struct {
	APIServerURL string `yaml:"apiServerURL"`
	// CAData is the PEM of the CA of the apiserver's certificate.
	CAData          string                        `yaml:"caData"`
	PublicAddresses clusterconfig.PublicAddresses `yaml:"publicAddresses"`
	// TenantDomain holds the cluster's tenant hostnames, *.<id>.apps.<it>.
	TenantDomain string                     `yaml:"tenantDomain"`
	Distribution clusterconfig.Distribution `yaml:"distribution"`
}

// PlatformConnection is the Platform's file. Once it exists it is the truth: a
// cluster config file that differs from it may be stale, so the operator
// changes the Platform here.
type PlatformConnection struct {
	// Domain is where the clusters reach the Platform.
	Domain string `yaml:"domain"`
	// PublicAddresses are those of the Platform's nodes.
	PublicAddresses clusterconfig.PublicAddresses `yaml:"publicAddresses"`
	// DefaultRunsWorkloads says whether the Platform's own cluster, "default",
	// also runs workloads, so that the Platform's services keep their
	// connection to it. Nothing registered says so reliably, and it must be
	// written either way.
	DefaultRunsWorkloads *bool `yaml:"defaultRunsWorkloads"`
	// Storage is the separate Storage cluster that s3. under Domain is
	// (ADR-0149), and NATS the one nats. is (ADR-0150); nil where the Platform
	// serves them.
	Storage *DataCluster `yaml:"storage,omitempty"`
	NATS    *DataCluster `yaml:"nats,omitempty"`
}

// DataCluster is what every join needs of a dedicated data cluster.
type DataCluster struct {
	PublicAddresses clusterconfig.PublicAddresses `yaml:"publicAddresses"`
}

func (d *DataCluster) validate(field string) error {
	if d == nil {
		return nil
	}
	if d.PublicAddresses.None {
		return fmt.Errorf("%s.publicAddresses: must list the addresses of the cluster's nodes", field)
	}
	if err := d.PublicAddresses.Validate(); err != nil {
		return fmt.Errorf("%s.publicAddresses: %w", field, err)
	}
	return nil
}

// dataCluster is what of a config file's dedicated cluster is recorded.
func dataCluster(d *clusterconfig.DataCluster) *DataCluster {
	if d == nil {
		return nil
	}
	return &DataCluster{PublicAddresses: d.PublicAddresses}
}

// Inventory is what the values directory holds about the installation.
type Inventory struct {
	Platform PlatformConnection
	// Clusters is by ID, without the bundled cluster.
	Clusters map[string]Connection
}

// LoadInventory reads the connection of every registered cluster, and of the
// one being joined if any. It fails, naming every problem, unless the
// directory holds all of them as registered: rendering the Platform from a
// directory that lacks one would cut its services off a cluster that may be
// ACTIVE (ADR-0147 section 4). Call it before changing anything.
func LoadInventory(valuesDir string, registered []*projectv1.ClusterInfo, joining string) (Inventory, error) {
	var problems []error
	platform, err := loadPlatform(valuesDir)
	if err != nil {
		problems = append(problems, fmt.Errorf("platform: %w", err))
	}

	clusters, err := loadClusters(valuesDir, registered, joining)
	if err != nil {
		problems = append(problems, err)
	}
	if err := errors.Join(problems...); err != nil {
		return Inventory{}, fmt.Errorf("the values directory %s does not hold every cluster; update it first:\n%w", valuesDir, err)
	}
	return Inventory{Platform: platform, Clusters: clusters}, nil
}

// loadClusters reads the connection of every registered cluster, and of the
// one being joined if any, naming every one it cannot.
func loadClusters(valuesDir string, registered []*projectv1.ClusterInfo, joining string) (map[string]Connection, error) {
	// The registered API server of each cluster needed, empty if not yet
	// registered.
	needed := map[string]string{}
	if joining != "" {
		needed[joining] = ""
	}
	for _, cluster := range registered {
		if cluster.GetClusterId() != BundledClusterID {
			needed[cluster.GetClusterId()] = cluster.GetApiServerUrl()
		}
	}
	clusters := map[string]Connection{}
	var problems []error
	for _, id := range slices.Sorted(maps.Keys(needed)) {
		connection, err := loadCluster(valuesDir, id, needed[id])
		if err != nil {
			problems = append(problems, fmt.Errorf("cluster %s: %w", id, err))
			continue
		}
		clusters[id] = connection
	}
	return clusters, errors.Join(problems...)
}

func loadPlatform(valuesDir string) (PlatformConnection, error) {
	platform, err := readConnection[PlatformConnection](valuesDir, platformDir)
	if err != nil {
		return PlatformConnection{}, err
	}
	if err := platform.validate(); err != nil {
		return PlatformConnection{}, fmt.Errorf("%s: %w", platformPath(valuesDir), err)
	}
	return platform, nil
}

func platformPath(valuesDir string) string {
	return filepath.Join(valuesDir, platformDir, connectionFile)
}

func (p PlatformConnection) validate() error {
	var problems []error
	if err := clusterconfig.ValidateDomain(p.Domain); err != nil {
		problems = append(problems, fmt.Errorf("domain: %w", err))
	}
	if err := p.PublicAddresses.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("publicAddresses: %w", err))
	}
	if p.DefaultRunsWorkloads == nil {
		problems = append(problems, errors.New("defaultRunsWorkloads: is required: true if the Platform's own cluster also runs workloads, else false"))
	}
	problems = append(problems, p.Storage.validate("storage"), p.NATS.validate("nats"))
	return errors.Join(problems...)
}

func loadCluster(valuesDir, id, registeredURL string) (Connection, error) {
	if err := clusterconfig.ValidateID(id); err != nil {
		return Connection{}, err
	}
	connection, err := readConnection[Connection](valuesDir, id)
	if err != nil {
		return Connection{}, err
	}
	if err := connection.validate(); err != nil {
		return Connection{}, err
	}
	if registeredURL != "" && connection.APIServerURL != registeredURL {
		return Connection{}, fmt.Errorf("apiServerURL is %s, but the cluster is registered with %s", connection.APIServerURL, registeredURL)
	}
	return connection, nil
}

var errMissing = errors.New("is missing")

// FindConnection reads the connection of one cluster, whatever is registered.
// found is false while the directory has no file of it.
func FindConnection(valuesDir, id string) (connection Connection, found bool, err error) {
	connection, err = loadCluster(valuesDir, id, "")
	switch {
	case errors.Is(err, errMissing):
		return Connection{}, false, nil
	case err != nil:
		return Connection{}, false, fmt.Errorf("cluster %s: %w", id, err)
	}
	return connection, true, nil
}

// RemoveJoinFiles deletes what join writes of one cluster: its generated layer
// and its connection file. The other layers are the operator's.
func RemoveJoinFiles(valuesDir, id string) error {
	if err := clusterconfig.ValidateID(id); err != nil {
		return err
	}
	if err := os.RemoveAll(GeneratedDir(valuesDir, id)); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(valuesDir, id, connectionFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func readConnection[T any](valuesDir, name string) (T, error) {
	var out T
	path := filepath.Join(valuesDir, name, connectionFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, fmt.Errorf("%s %w", path, errMissing)
	}
	if err != nil {
		return out, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return out, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(new(T)); !errors.Is(err, io.EOF) {
		return out, fmt.Errorf("%s: must hold one document", path)
	}
	return out, nil
}

func (c Connection) validate() error {
	var problems []error
	if u, err := url.Parse(c.APIServerURL); err != nil || u.Scheme != "https" || u.Host == "" {
		problems = append(problems, fmt.Errorf("apiServerURL: %q must be an https URL", c.APIServerURL))
	}
	if err := validateCA(c.CAData); err != nil {
		problems = append(problems, fmt.Errorf("caData: %w", err))
	}
	if err := c.PublicAddresses.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("publicAddresses: %w", err))
	}
	if err := clusterconfig.ValidateDomain(c.TenantDomain); err != nil {
		problems = append(problems, fmt.Errorf("tenantDomain: %w", err))
	}
	if err := c.Distribution.Validate(); err != nil {
		problems = append(problems, fmt.Errorf("distribution: %w", err))
	}
	return errors.Join(problems...)
}

// validateCA accepts certificates only, so that a key cannot reach the shared
// directory by mistake. Its errors do not echo the data for the same reason.
func validateCA(data string) error {
	rest := []byte(data)
	count := 0
	for len(bytes.TrimSpace(rest)) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return errors.New("must be PEM certificates and nothing else")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return fmt.Errorf("parse a certificate: %w", err)
		}
		count++
	}
	if count == 0 {
		return errors.New("is required: the PEM of the apiserver's CA")
	}
	return nil
}

// WriteConnection records a cluster's connection.
func WriteConnection(valuesDir, id string, connection Connection) error {
	if err := errors.Join(clusterconfig.ValidateID(id), connection.validate()); err != nil {
		return fmt.Errorf("write the connection of %q: %w", id, err)
	}
	return writeConnection(valuesDir, id, connection)
}

// WritePlatformConnection records what concerns the Platform.
func WritePlatformConnection(valuesDir string, platform PlatformConnection) error {
	if err := platform.validate(); err != nil {
		return fmt.Errorf("write the Platform's connection: %w", err)
	}
	return writeConnection(valuesDir, platformDir, platform)
}

func writeConnection(valuesDir, name string, value any) error {
	doc, err := encode(connectionHeader, value)
	if err == nil {
		err = replaceFile(filepath.Join(valuesDir, name, connectionFile), doc)
	}
	if err != nil {
		return fmt.Errorf("write the connection of %s: %w", name, err)
	}
	return nil
}

// replaceFile writes aside and renames, so that a failure leaves the old file
// whole. The directory is shared, and what this writes holds no secret.
func replaceFile(path string, content []byte) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	next, err := os.CreateTemp(filepath.Dir(path), ".connection-")
	if err != nil {
		return err
	}
	defer func() {
		if cleanup := os.Remove(next.Name()); err != nil && cleanup != nil && !errors.Is(cleanup, fs.ErrNotExist) {
			err = errors.Join(err, cleanup)
		}
	}()
	_, writeErr := next.Write(content)
	if err := errors.Join(writeErr, next.Chmod(0o644), next.Close()); err != nil {
		return err
	}
	return os.Rename(next.Name(), path)
}

// EgressPortLimits limits tenant egress to the public ports on every node of
// the installation (SEC-018). An address that two of them share, behind one
// NAT, gets one limit with both sets of ports: the orchestrator refuses limits
// that overlap. The result is empty, not nil, only when every file says
// "none".
func (inv Inventory) EgressPortLimits() []EgressPortLimit {
	limits := []EgressPortLimit{}
	at := map[netip.Addr]int{}
	add := func(addresses clusterconfig.PublicAddresses, ports []int) {
		for _, raw := range addresses.List {
			// LoadInventory has validated every address.
			address := netip.MustParseAddr(raw)
			i, seen := at[address]
			if !seen {
				at[address] = len(limits)
				limits = append(limits, EgressPortLimit{
					CIDR:  netip.PrefixFrom(address, address.BitLen()).String(),
					Ports: slices.Clone(ports),
				})
				continue
			}
			union := slices.Concat(limits[i].Ports, ports)
			slices.Sort(union)
			limits[i].Ports = slices.Compact(union)
		}
	}
	// The same order and ports as wire.sh's mc_egress_port_limits.
	platformPorts := publicPorts
	if inv.Platform.NATS == nil {
		platformPorts = append(slices.Clone(publicPorts), tenantNATSPort)
	}
	add(inv.Platform.PublicAddresses, platformPorts)
	for _, id := range slices.Sorted(maps.Keys(inv.Clusters)) {
		add(inv.Clusters[id].PublicAddresses, publicPorts)
	}
	if storage := inv.Platform.Storage; storage != nil {
		add(storage.PublicAddresses, []int{publicPort})
	}
	if nats := inv.Platform.NATS; nats != nil {
		add(nats.PublicAddresses, []int{tenantNATSPort})
	}
	return limits
}
