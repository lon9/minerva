// Package clusterconfig reads the file that describes one workload cluster to
// the commands that create and join it (ADR-0147 section 2, design
// docs/design/cluster-autoscaling-design.md 6.2).
package clusterconfig

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/lon9/minerva/pkg/clusterarch"
	"github.com/lon9/minerva/pkg/secretref"
)

// Distribution says who builds the cluster's Kubernetes.
type Distribution string

const (
	// DistributionK3s is the one distribution `create` builds (ADR-0147
	// section 3).
	DistributionK3s Distribution = "k3s"
	// DistributionExisting is a cluster the operator built and maintains.
	DistributionExisting Distribution = "existing"
)

// Validate says why d is not a distribution.
func (d Distribution) Validate() error {
	if d != DistributionK3s && d != DistributionExisting {
		return fmt.Errorf("%q must be %q or %q", d, DistributionK3s, DistributionExisting)
	}
	return nil
}

// AdmissionMode says how the network is opened between the new cluster, the
// Platform and the other clusters, which differs per environment.
type AdmissionMode string

const (
	// AdmissionManual prints what must be allowed and waits for the operator.
	AdmissionManual AdmissionMode = "manual"
	// AdmissionHook runs the operator's executable to allow it.
	AdmissionHook AdmissionMode = "hook"
)

// bundledClusterID is the cluster the Platform's migration seeds for the
// single-cluster setup; it is never created or joined.
const bundledClusterID = "default"

// reservedIDs would make a cluster's directory in the values directory,
// <valuesDir>/<id>/, one that is not a workload cluster's: the layers every
// cluster shares (base, shared), the Platform's and the data clusters'.
var reservedIDs = []string{"base", "shared", "platform", "storage", "nats"}

// ValidateID says why id cannot name a workload cluster to join.
func ValidateID(id string) error {
	switch {
	case id == bundledClusterID:
		return fmt.Errorf("%q is the Platform's bundled cluster and cannot be joined", bundledClusterID)
	case slices.Contains(reservedIDs, id):
		return fmt.Errorf("%q is reserved: it names a directory of the values directory", id)
	case len(validation.IsDNS1035Label(id)) > 0:
		// The ID becomes a label of the tenant hostname (ADR-0080 section 6).
		return fmt.Errorf("%q must be a DNS-1035 label of at most %d characters", id, validation.DNS1035LabelMaxLength)
	}
	return nil
}

// Config describes one workload cluster. Load returns it with every path made
// absolute, so it means the same whatever directory a later step runs in.
type Config struct {
	ID           string       `yaml:"id"`
	Arch         string       `yaml:"arch"`
	Domain       string       `yaml:"domain"`
	Distribution Distribution `yaml:"distribution"`
	// Nodes are the machines of a k3s cluster, reached over SSH.
	Nodes []Node `yaml:"nodes"`
	// KubeconfigFile is the administrator's access to the cluster.
	KubeconfigFile string `yaml:"kubeconfigFile"`
	// APIServerURL is where the Platform's services reach the cluster's
	// apiserver, which may differ from the URL the operator's own access uses.
	// It is registered, and the JWKS URL is built from it.
	APIServerURL string   `yaml:"apiServerURL"`
	Platform     Platform `yaml:"platform"`
	// PublicAddresses are those of this cluster's nodes.
	PublicAddresses PublicAddresses `yaml:"publicAddresses"`
	// ACME is the account join's certificate issuers register.
	ACME ACME `yaml:"acme"`
	// ValuesDir is the shared Helm values directory of all clusters, the
	// source of truth for what the Platform is configured with (ADR-0147).
	ValuesDir        string           `yaml:"valuesDir"`
	Secrets          Secrets          `yaml:"secrets"`
	Capacity         Capacity         `yaml:"capacity"`
	NetworkAdmission NetworkAdmission `yaml:"networkAdmission"`
	// CredentialProviderFile is registry-credential-provider built for the
	// nodes of a k3s cluster: their kubelets pull tenant images with it
	// (ADR-0132). join puts it on them as it is.
	CredentialProviderFile string `yaml:"credentialProviderFile"`
	// Registry is where secrets.registryPullToken pulls our private images
	// from, for the nodes of a k3s cluster.
	Registry Registry `yaml:"registry"`
}

// Node is one machine reached over SSH.
type Node struct {
	Host string `yaml:"host"`
	// Role is RoleServer if left out.
	Role       NodeRole `yaml:"role"`
	SSHUser    string   `yaml:"sshUser"`
	SSHKeyFile string   `yaml:"sshKeyFile"`
}

// Platform is the cluster the Platform runs on, and the operator's access to
// it.
type Platform struct {
	KubeconfigFile string `yaml:"kubeconfigFile"`
	// Domain is where the new cluster reaches the Platform: api., registry.,
	// s3., and on the workload entry point workload., hydra., iam-authz. and
	// otlp. under it. Domain at the top level is the tenants' instead.
	Domain string `yaml:"domain"`
	// APIServerURL is where a k3s cluster's apiserver reads the keys of the
	// Platform's tokens, which may differ from the URL in KubeconfigFile.
	APIServerURL string `yaml:"apiServerURL"`
	// PublicAddresses are those of the Platform's nodes.
	PublicAddresses PublicAddresses `yaml:"publicAddresses"`
	// Storage is the Storage cluster, if the object store runs in one of its
	// own (ADR-0149): s3. under Domain is then that cluster's one public
	// entrance, and the workload entry point serves no S3.
	Storage *DataCluster `yaml:"storage"`
	// NATS is the Tenant NATS cluster, if it is not the Platform's (ADR-0150):
	// nats. under Domain is then that cluster.
	NATS *DataCluster `yaml:"nats"`
}

// DataCluster is a cluster that runs one data service of the Platform and no
// workloads.
type DataCluster struct {
	// PublicAddresses are those of this cluster's nodes.
	PublicAddresses PublicAddresses `yaml:"publicAddresses"`
	// KubeconfigFile is the administrator's access to the NATS cluster, whose
	// NetworkPolicy join changes. Storage needs none.
	KubeconfigFile string `yaml:"kubeconfigFile"`
}

// Secrets holds references ("file:/path" or "env:NAME"), never values.
type Secrets struct {
	DNSToken string `yaml:"dnsToken"`
	// RegistryPullToken is needed only to pull private images.
	RegistryPullToken string `yaml:"registryPullToken"`
	// AlertmanagerWebhook is where the cluster's own Alertmanager sends its
	// alerts; the URL carries its own credential.
	AlertmanagerWebhook string `yaml:"alertmanagerWebhook"`
}

// ACME is the account the cluster's certificate issuers register with.
type ACME struct {
	// Email is the contact address.
	Email string `yaml:"email"`
	// Server is the directory URL; DefaultACMEServer if left out.
	Server string `yaml:"server"`
}

// DefaultACMEServer is Let's Encrypt's production directory.
const DefaultACMEServer = "https://acme-v02.api.letsencrypt.org/directory"

// Both values go into manifests as plain text, so they are held to characters
// that cannot change a document's structure.
var (
	acmeEmail  = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	acmeServer = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9._~/-]*)?$`)
)

// Capacity is the initial value of the cluster's lines (ADR-0146). A line left
// at 0 takes the Project Service's default, and the Project Service checks the
// result again; after registration the database owns the lines.
type Capacity struct {
	PlacementUnits    int `yaml:"placementUnits"`
	CapacityUnits     int `yaml:"capacityUnits"`
	FunctionPlacement int `yaml:"functionPlacement"`
	FunctionCapacity  int `yaml:"functionCapacity"`
}

// NetworkAdmission is the environment's way of opening the network.
type NetworkAdmission struct {
	Mode AdmissionMode `yaml:"mode"`
	Hook string        `yaml:"hook"`
}

// Load reads the file at path. It changes nothing and returns every problem it
// finds, one per line. Relative paths are relative to the file's directory and
// a leading "~/" is the home directory. Files holding credentials must not be
// accessible to other users.
func Load(path string) (Config, error) {
	cfg, err := decode(path)
	if err != nil {
		return Config{}, fmt.Errorf("cluster config %s: %w", path, err)
	}
	v := &validator{base: filepath.Dir(path)}
	cfg = v.config(cfg)
	if err := errors.Join(v.problems...); err != nil {
		return Config{}, fmt.Errorf("cluster config %s is invalid:\n%w", path, err)
	}
	return cfg, nil
}

func decode(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	// A misspelled key must not silently leave its setting unset.
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, errors.New("the file is empty")
		}
		return Config{}, err
	}
	if err := dec.Decode(new(Config)); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("the file must hold one document")
	}
	return cfg, nil
}

// validator collects the problems of one file. Its methods return the settings
// with their paths resolved, leaving the input unchanged.
type validator struct {
	base     string
	problems []error
}

func (v *validator) fail(field, format string, args ...any) {
	v.problems = append(v.problems, fmt.Errorf("%s: "+format, append([]any{field}, args...)...))
}

func (v *validator) config(c Config) Config {
	v.identity(c)
	c.Nodes, c.KubeconfigFile = v.machines(c)
	c.CredentialProviderFile = v.nodeAccess(c)
	if err := ValidateAPIServerURL(c.APIServerURL); err != nil {
		v.fail("apiServerURL", "%v", err)
	}
	c.Platform.KubeconfigFile = v.credentialFile("platform.kubeconfigFile", c.Platform.KubeconfigFile)
	v.domain("platform.domain", c.Platform.Domain)
	v.addresses("publicAddresses", c.PublicAddresses)
	v.addresses("platform.publicAddresses", c.Platform.PublicAddresses)
	c.Platform.Storage = v.dataCluster("platform.storage", c.Platform.Storage)
	c.Platform.NATS = v.dataCluster("platform.nats", c.Platform.NATS)
	if s := c.Platform.Storage; s != nil && s.KubeconfigFile != "" {
		v.fail("platform.storage.kubeconfigFile", "is not used: join changes nothing in the Storage cluster")
	}
	c.ValuesDir = v.directory("valuesDir", c.ValuesDir)
	c.Secrets.DNSToken = v.secret("secrets.dnsToken", c.Secrets.DNSToken)
	if c.Secrets.RegistryPullToken != "" {
		c.Secrets.RegistryPullToken = v.secret("secrets.registryPullToken", c.Secrets.RegistryPullToken)
	}
	c.Secrets.AlertmanagerWebhook = v.secret("secrets.alertmanagerWebhook", c.Secrets.AlertmanagerWebhook)
	c.ACME = v.acme(c.ACME)
	v.lines("capacity.placementUnits", c.Capacity.PlacementUnits, "capacity.capacityUnits", c.Capacity.CapacityUnits)
	v.lines("capacity.functionPlacement", c.Capacity.FunctionPlacement, "capacity.functionCapacity", c.Capacity.FunctionCapacity)
	c.NetworkAdmission = v.admission(c.NetworkAdmission)
	return c
}

func (v *validator) acme(a ACME) ACME {
	if !acmeEmail.MatchString(a.Email) {
		v.fail("acme.email", "%q must be the contact address of the ACME account, such as ops@example.com", a.Email)
	}
	if a.Server == "" {
		a.Server = DefaultACMEServer
	}
	if !acmeServer.MatchString(a.Server) {
		v.fail("acme.server", "%q must be the https URL of an ACME directory", a.Server)
	}
	return a
}

func (v *validator) identity(c Config) {
	if err := ValidateID(c.ID); err != nil {
		v.fail("id", "%v", err)
	}
	if !clusterarch.Valid(c.Arch) {
		v.fail("arch", "%q must be amd64 or arm64", c.Arch)
	}
	v.domain("domain", c.Domain)
}

func (v *validator) domain(field, name string) {
	if err := ValidateDomain(name); err != nil {
		v.fail(field, "%v", err)
	}
}

// ValidateDomain says why name cannot be the domain of the Platform or of
// tenants' hostnames.
func ValidateDomain(name string) error {
	if len(validation.IsDNS1123Subdomain(name)) > 0 || !strings.Contains(name, ".") {
		return fmt.Errorf("%q must be a domain name such as example.com", name)
	}
	return nil
}

// apiServerURL is an https origin: a host name, an IPv4 address or an IPv6
// address in brackets, with an optional port. It goes into YAML and has paths
// appended to it, so it can hold nothing else.
var apiServerURL = regexp.MustCompile(`^https://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]+)?$`)

// ValidateAPIServerURL says why raw cannot be the URL the Platform reaches a
// cluster's apiserver at.
func ValidateAPIServerURL(raw string) error {
	invalid := fmt.Errorf("%q must be an https URL with nothing after the host and port, such as https://api-w3.example.com:6443", raw)
	if !apiServerURL.MatchString(raw) {
		// It may hold credentials typed by mistake.
		if strings.Contains(raw, "@") {
			return errors.New("must not hold credentials")
		}
		return invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return invalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return invalid
		}
	}
	return nil
}

func (v *validator) addresses(field string, a PublicAddresses) {
	if err := a.Validate(); err != nil {
		v.fail(field, "%v", err)
	}
}

// dataCluster checks a dedicated cluster, which has an address since the
// workload clusters reach it from outside.
func (v *validator) dataCluster(field string, d *DataCluster) *DataCluster {
	if d == nil {
		return nil
	}
	out := *d
	if out.PublicAddresses.None {
		v.fail(field+".publicAddresses", "must list the addresses of the cluster's nodes")
	} else {
		v.addresses(field+".publicAddresses", out.PublicAddresses)
	}
	if out.KubeconfigFile != "" {
		out.KubeconfigFile = v.credentialFile(field+".kubeconfigFile", out.KubeconfigFile)
	}
	return &out
}

// machines checks how the cluster is reached: by its apiserver, and for k3s
// also by SSH to its nodes.
func (v *validator) machines(c Config) ([]Node, string) {
	switch c.Distribution {
	case DistributionK3s:
		return v.nodes(c.Nodes), v.credentialFile("kubeconfigFile", c.KubeconfigFile)
	case DistributionExisting:
		if len(c.Nodes) > 0 {
			v.fail("nodes", "is only for distribution %q", DistributionK3s)
		}
		return nil, v.credentialFile("kubeconfigFile", c.KubeconfigFile)
	default:
		v.fail("distribution", "%v", c.Distribution.Validate())
		return c.Nodes, c.KubeconfigFile
	}
}

// secret checks a reference and that it resolves now. Errors never echo it,
// since it may be a secret pasted by mistake.
func (v *validator) secret(field, ref string) string {
	scheme, target, _ := strings.Cut(ref, ":")
	if target == "" || (scheme != "file" && scheme != "env") {
		v.fail(field, "must be a reference, file:/path or env:NAME")
		return ref
	}
	if scheme == "file" {
		before := len(v.problems)
		ref = "file:" + v.credentialFile(field, target)
		if len(v.problems) > before {
			return ref
		}
	}
	if _, err := secretref.NewResolver().Resolve(context.Background(), ref); err != nil {
		v.fail(field, "%v", err)
	}
	return ref
}

// stat resolves a required path and returns what is there.
func (v *validator) stat(field, path string) (string, fs.FileInfo, bool) {
	if path == "" {
		v.fail(field, "is required")
		return "", nil, false
	}
	resolved, err := v.resolve(path)
	if err != nil {
		v.fail(field, "%v", err)
		return path, nil, false
	}
	info, err := os.Stat(resolved)
	if err != nil {
		v.fail(field, "%v", err)
		return resolved, nil, false
	}
	return resolved, info, true
}

func (v *validator) resolve(path string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, rest), nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(v.base, path)
	}
	return filepath.Abs(path)
}

func (v *validator) credentialFile(field, path string) string {
	resolved, info, ok := v.stat(field, path)
	switch {
	case !ok:
	case !info.Mode().IsRegular():
		v.fail(field, "%s is not a regular file", resolved)
	case info.Mode().Perm()&0o077 != 0:
		v.fail(field, "%s is accessible to other users (mode %04o); run chmod 600 on it", resolved, info.Mode().Perm())
	}
	return resolved
}

func (v *validator) directory(field, path string) string {
	resolved, info, ok := v.stat(field, path)
	if ok && !info.IsDir() {
		v.fail(field, "%s is not a directory", resolved)
	}
	return resolved
}

func (v *validator) lines(placementField string, placement int, capacityField string, capacity int) {
	if placement < 0 {
		v.fail(placementField, "%d must not be negative", placement)
	}
	if capacity < 0 {
		v.fail(capacityField, "%d must not be negative", capacity)
	}
	if capacity > 0 && placement > capacity {
		v.fail(placementField, "%d must not exceed %s %d", placement, capacityField, capacity)
	}
}

func (v *validator) admission(a NetworkAdmission) NetworkAdmission {
	switch a.Mode {
	case AdmissionManual:
		if a.Hook != "" {
			v.fail("networkAdmission.hook", "is only for mode %q", AdmissionHook)
		}
	case AdmissionHook:
		resolved, info, ok := v.stat("networkAdmission.hook", a.Hook)
		if ok && (!info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0) {
			v.fail("networkAdmission.hook", "%s is not an executable file", resolved)
		}
		a.Hook = resolved
	default:
		v.fail("networkAdmission.mode", "%q must be %q or %q", a.Mode, AdmissionManual, AdmissionHook)
	}
	return a
}
