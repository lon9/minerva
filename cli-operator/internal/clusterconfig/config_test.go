package clusterconfig

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fixture is a directory holding a config file and the files it refers to.
type fixture struct {
	dir  string
	home string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	f := fixture{dir: t.TempDir(), home: t.TempDir()}
	t.Setenv("HOME", f.home)
	for _, name := range []string{"ssh.key", "platform.kubeconfig", "workload.kubeconfig", "dns.token", "pull.token", "webhook.url"} {
		f.write(t, filepath.Join(f.dir, name), "x", 0o600)
	}
	f.write(t, filepath.Join(f.dir, "provider"), elfProgram(elf.EM_X86_64), 0o755)
	f.write(t, filepath.Join(f.dir, "provider-arm64"), elfProgram(elf.EM_AARCH64), 0o755)
	if err := os.Mkdir(filepath.Join(f.dir, "values"), 0o700); err != nil {
		t.Fatal(err)
	}
	return f
}

// elfProgram is the header of a Linux executable for machine, which is all
// that Load reads of one.
func elfProgram(machine elf.Machine) string {
	header := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(machine), Version: uint32(elf.EV_CURRENT), Ehsize: 64}
	copy(header.Ident[:], elf.ELFMAG)
	header.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	header.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	header.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	var out bytes.Buffer
	if err := binary.Write(&out, binary.LittleEndian, header); err != nil {
		panic(err)
	}
	return out.String()
}

func (f fixture) write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	// WriteFile's mode is narrowed by the umask.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) load(t *testing.T, content string) (Config, error) {
	t.Helper()
	path := filepath.Join(f.dir, "cluster.yaml")
	f.write(t, path, content, 0o644)
	return Load(path)
}

const k3sConfig = `
id: w3
arch: amd64
domain: example.com
distribution: k3s
kubeconfigFile: workload.kubeconfig
credentialProviderFile: provider
apiServerURL: https://api-w3.platform.example.com:6443
publicAddresses: [192.0.2.10, "2001:db8::10"]
nodes:
  - host: 192.0.2.10
    sshUser: ubuntu
    sshKeyFile: ssh.key
platform:
  kubeconfigFile: platform.kubeconfig
  apiServerURL: https://api.platform.example.com:6443
  domain: platform.example.com
  publicAddresses: [198.51.100.1]
valuesDir: values
secrets:
  dnsToken: file:dns.token
  alertmanagerWebhook: file:webhook.url
acme:
  email: ops@example.com
networkAdmission:
  mode: manual
`

const existingConfig = `
id: w4
arch: arm64
domain: example.com
distribution: existing
kubeconfigFile: workload.kubeconfig
apiServerURL: https://[2001:db8::10]:6443
publicAddresses: none
platform:
  kubeconfigFile: platform.kubeconfig
  domain: platform.example.com
  publicAddresses: [198.51.100.1]
valuesDir: values
secrets:
  dnsToken: env:MINERVA_TEST_DNS_TOKEN
  registryPullToken: file:pull.token
  alertmanagerWebhook: env:MINERVA_TEST_WEBHOOK
acme:
  email: ops@example.com
  server: https://acme-staging-v02.api.letsencrypt.org/directory
capacity:
  placementUnits: 100
  capacityUnits: 200
networkAdmission:
  mode: hook
  hook: open-network.sh
`

func TestLoad_ResolvesPathsAgainstTheConfigDirectory(t *testing.T) {
	f := newFixture(t)

	cfg, err := f.load(t, k3sConfig)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	for what, pair := range map[string][2]string{
		"ssh key":             {cfg.Nodes[0].SSHKeyFile, filepath.Join(f.dir, "ssh.key")},
		"platform kubeconfig": {cfg.Platform.KubeconfigFile, filepath.Join(f.dir, "platform.kubeconfig")},
		"values directory":    {cfg.ValuesDir, filepath.Join(f.dir, "values")},
		"DNS token":           {cfg.Secrets.DNSToken, "file:" + filepath.Join(f.dir, "dns.token")},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, want %q", what, pair[0], pair[1])
		}
	}
	if want := []string{"192.0.2.10", "2001:db8::10"}; !slices.Equal(cfg.PublicAddresses.List, want) || cfg.PublicAddresses.None {
		t.Errorf("public addresses = %+v, want %v", cfg.PublicAddresses, want)
	}
	if cfg.Platform.Domain != "platform.example.com" {
		t.Errorf("platform domain = %q", cfg.Platform.Domain)
	}
	if cfg.ID != "w3" || cfg.Arch != "amd64" || cfg.Distribution != DistributionK3s {
		t.Errorf("config = %+v", cfg)
	}
}

func TestLoad_ExistingClusterWithAHookAndAnEnvSecret(t *testing.T) {
	f := newFixture(t)
	t.Setenv("MINERVA_TEST_DNS_TOKEN", "token")
	t.Setenv("MINERVA_TEST_WEBHOOK", "https://discord.com/api/webhooks/1/x")
	f.write(t, filepath.Join(f.dir, "open-network.sh"), "#!/bin/sh\n", 0o755)

	cfg, err := f.load(t, existingConfig)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// "none" says there is no public address, which leaving the field out does not.
	if !cfg.PublicAddresses.None || len(cfg.PublicAddresses.List) != 0 {
		t.Errorf("public addresses = %+v, want none", cfg.PublicAddresses)
	}
	if cfg.Secrets.DNSToken != "env:MINERVA_TEST_DNS_TOKEN" {
		t.Errorf("env reference = %q, want it unchanged", cfg.Secrets.DNSToken)
	}
	if cfg.NetworkAdmission.Hook != filepath.Join(f.dir, "open-network.sh") {
		t.Errorf("hook = %q", cfg.NetworkAdmission.Hook)
	}
	if cfg.Capacity != (Capacity{PlacementUnits: 100, CapacityUnits: 200}) {
		t.Errorf("capacity = %+v", cfg.Capacity)
	}
}

func TestLoad_ACMEServer(t *testing.T) {
	f := newFixture(t)
	cfg, err := f.load(t, k3sConfig)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ACME.Server != DefaultACMEServer {
		t.Errorf("server left out = %q, want Let's Encrypt production", cfg.ACME.Server)
	}
	if cfg.Secrets.AlertmanagerWebhook != "file:"+filepath.Join(f.dir, "webhook.url") {
		t.Errorf("webhook reference = %q", cfg.Secrets.AlertmanagerWebhook)
	}

	staging := "https://acme-staging-v02.api.letsencrypt.org/directory"
	cfg, err = f.load(t, strings.Replace(k3sConfig, "email: ops@example.com", "email: ops@example.com\n  server: "+staging, 1))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ACME.Server != staging {
		t.Errorf("server = %q", cfg.ACME.Server)
	}
}

func TestLoad_K3sNodesAndImageAccess(t *testing.T) {
	f := newFixture(t)
	content := strings.NewReplacer(
		"    sshKeyFile: ssh.key\n", "    sshKeyFile: ssh.key\n  - {host: 192.0.2.11, sshUser: ubuntu, sshKeyFile: ssh.key, role: agent}\n",
		"  dnsToken: file:dns.token\n", "  dnsToken: file:dns.token\n  registryPullToken: file:pull.token\n",
	).Replace(k3sConfig) + "registry: {host: \"registry.example.com:5000\", username: acme-bot}\n"

	cfg, err := f.load(t, content)

	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// A role left out is a server's.
	if cfg.Nodes[0].Role != RoleServer || cfg.Nodes[1].Role != RoleAgent {
		t.Errorf("roles = %q, %q", cfg.Nodes[0].Role, cfg.Nodes[1].Role)
	}
	if cfg.Registry != (Registry{Host: "registry.example.com:5000", Username: "acme-bot"}) {
		t.Errorf("registry = %+v", cfg.Registry)
	}
	if want := filepath.Join(f.dir, "provider"); cfg.CredentialProviderFile != want {
		t.Errorf("credentialProviderFile = %s, want %s", cfg.CredentialProviderFile, want)
	}
	if cfg.KubeconfigFile == "" || cfg.Platform.APIServerURL != "https://api.platform.example.com:6443" {
		t.Errorf("config = %+v", cfg)
	}
}

func TestLoad_ExpandsTheHomeDirectory(t *testing.T) {
	f := newFixture(t)
	f.write(t, filepath.Join(f.home, "key"), "x", 0o600)

	cfg, err := f.load(t, strings.Replace(k3sConfig, "sshKeyFile: ssh.key", "sshKeyFile: ~/key", 1))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Nodes[0].SSHKeyFile != filepath.Join(f.home, "key") {
		t.Errorf("ssh key = %q", cfg.Nodes[0].SSHKeyFile)
	}
}

func TestLoad_RejectsInvalidSettings(t *testing.T) {
	replace := func(base, old, new string) string {
		if !strings.Contains(base, old) {
			panic("test setup: " + old)
		}
		return strings.Replace(base, old, new, 1)
	}
	t.Setenv("MINERVA_TEST_DNS_TOKEN", "token")
	t.Setenv("MINERVA_TEST_WEBHOOK", "https://discord.com/api/webhooks/1/x")
	cases := []struct {
		name string
		yaml string
		want string // a fragment of the error
	}{
		{"unknown field", k3sConfig + "state: ACTIVE\n", "state"},
		{"second document", k3sConfig + "---\nid: w9\n", "one document"},
		{"empty file", "", "empty"},
		{"no id", replace(k3sConfig, "id: w3\n", ""), "id"},
		{"id is not a label", replace(k3sConfig, "id: w3", "id: W_3"), "id"},
		{"id is too long", replace(k3sConfig, "id: w3", "id: "+strings.Repeat("a", 64)), "id"},
		{"bundled cluster id", replace(k3sConfig, "id: w3", "id: default"), "default"},
		{"unknown arch", replace(k3sConfig, "arch: amd64", "arch: x86"), "arch"},
		{"no domain", replace(k3sConfig, "domain: example.com\n", ""), "domain"},
		{"domain with a scheme", replace(k3sConfig, "domain: example.com", "domain: https://example.com"), "domain"},
		{"single-label domain", replace(k3sConfig, "domain: example.com", "domain: localhost"), "domain"},
		{"unknown distribution", replace(k3sConfig, "distribution: k3s", "distribution: kubeadm"), "distribution"},
		{"k3s without nodes", replace(k3sConfig, "nodes:\n  - host: 192.0.2.10\n    sshUser: ubuntu\n    sshKeyFile: ssh.key\n", ""), "nodes"},
		{"node without a host", replace(k3sConfig, "host: 192.0.2.10", `host: ""`), "nodes[0].host"},
		{"node without a user", replace(k3sConfig, "sshUser: ubuntu", `sshUser: ""`), "nodes[0].sshUser"},
		{"node without a key", replace(k3sConfig, "sshKeyFile: ssh.key", `sshKeyFile: ""`), "nodes[0].sshKeyFile"},
		{"k3s without a kubeconfig", replace(k3sConfig, "kubeconfigFile: workload.kubeconfig\n", ""), "kubeconfigFile"},
		{"unknown node role", replace(k3sConfig, "sshUser: ubuntu", "sshUser: ubuntu\n    role: worker"), "nodes[0].role"},
		{"agents only", replace(k3sConfig, "sshUser: ubuntu", "sshUser: ubuntu\n    role: agent"), "server"},
		{"a node listed twice", replace(k3sConfig, "    sshKeyFile: ssh.key\n", "    sshKeyFile: ssh.key\n  - {host: 192.0.2.10, sshUser: ubuntu, sshKeyFile: ssh.key}\n"), "nodes[1].host"},
		{"k3s without the Platform's apiserver", replace(k3sConfig, "  apiServerURL: https://api.platform.example.com:6443\n", ""), "platform.apiServerURL"},
		{"the Platform's apiserver with a path", replace(k3sConfig, "api.platform.example.com:6443", "api.platform.example.com:6443/k8s"), "platform.apiServerURL"},
		{"existing with the Platform's apiserver", replace(existingConfig, "  domain: platform.example.com", "  domain: platform.example.com\n  apiServerURL: https://api.platform.example.com:6443"), "platform.apiServerURL"},
		{"k3s without the credential provider", replace(k3sConfig, "credentialProviderFile: provider\n", ""), "credentialProviderFile"},
		{"a missing credential provider", replace(k3sConfig, "credentialProviderFile: provider", "credentialProviderFile: absent"), "credentialProviderFile"},
		{"a credential provider that is no program", replace(k3sConfig, "credentialProviderFile: provider", "credentialProviderFile: ssh.key"), "credentialProviderFile"},
		{"a credential provider of another architecture", replace(k3sConfig, "credentialProviderFile: provider", "credentialProviderFile: provider-arm64"), "arm64"},
		{"existing with a credential provider", existingConfig + "credentialProviderFile: provider\n", "credentialProviderFile"},
		{"a pull token without its registry", replace(k3sConfig, "  dnsToken: file:dns.token\n", "  dnsToken: file:dns.token\n  registryPullToken: file:pull.token\n"), "registry.host"},
		{"a registry without a user", replace(k3sConfig, "  dnsToken: file:dns.token\n", "  dnsToken: file:dns.token\n  registryPullToken: file:pull.token\n") + "registry: {host: ghcr.io}\n", "registry.username"},
		{"a registry with a scheme", replace(k3sConfig, "  dnsToken: file:dns.token\n", "  dnsToken: file:dns.token\n  registryPullToken: file:pull.token\n") + "registry: {host: \"https://ghcr.io\", username: acme}\n", "registry.host"},
		{"a user name with a quote", replace(k3sConfig, "  dnsToken: file:dns.token\n", "  dnsToken: file:dns.token\n  registryPullToken: file:pull.token\n") + "registry: {host: ghcr.io, username: 'a\"b'}\n", "registry.username"},
		{"a registry without a token", k3sConfig + "registry: {host: ghcr.io, username: acme}\n", "registry"},
		{"existing with a registry", existingConfig + "registry: {host: ghcr.io, username: acme}\n", "registry"},
		{"existing without a kubeconfig", replace(existingConfig, "kubeconfigFile: workload.kubeconfig\n", ""), "kubeconfigFile"},
		{"existing with nodes", existingConfig + "nodes:\n  - {host: h, sshUser: u, sshKeyFile: ssh.key}\n", "nodes"},
		{"no platform kubeconfig", replace(k3sConfig, "  kubeconfigFile: platform.kubeconfig", `  kubeconfigFile: ""`), "platform.kubeconfigFile"},
		{"no platform domain", replace(k3sConfig, "  domain: platform.example.com\n", ""), "platform.domain"},
		{"platform domain with a scheme", replace(k3sConfig, "domain: platform.example.com", "domain: https://platform.example.com"), "platform.domain"},
		{"single-label platform domain", replace(k3sConfig, "domain: platform.example.com", "domain: localhost"), "platform.domain"},
		// <valuesDir>/<id>/ would be one of the layers every cluster shares, or the Platform's.
		{"id of the base layer", replace(k3sConfig, "id: w3", "id: base"), "reserved"},
		{"id of the shared layer", replace(k3sConfig, "id: w3", "id: shared"), "reserved"},
		{"id of the Platform", replace(k3sConfig, "id: w3", "id: platform"), "reserved"},
		{"public addresses left out", replace(k3sConfig, "publicAddresses: [192.0.2.10, \"2001:db8::10\"]\n", ""), "publicAddresses"},
		{"empty list of public addresses", replace(k3sConfig, "[192.0.2.10, \"2001:db8::10\"]", "[]"), "none"},
		{"public addresses as another word", replace(k3sConfig, "[192.0.2.10, \"2001:db8::10\"]", "unknown"), "none"},
		{"no platform public addresses", replace(k3sConfig, "  publicAddresses: [198.51.100.1]\n", ""), "platform.publicAddresses"},
		{"public address that is a name", replace(k3sConfig, "198.51.100.1", "lb.example.com"), "platform.publicAddresses"},
		{"public address with a prefix", replace(k3sConfig, "198.51.100.1", "198.51.100.0/24"), "platform.publicAddresses"},
		// The orchestrator refuses a limit inside a range it denies: allowing ports there would open it.
		{"private address", replace(k3sConfig, "198.51.100.1", "10.0.0.5"), "platform.publicAddresses"},
		{"carrier-grade NAT address", replace(k3sConfig, "198.51.100.1", "100.64.0.1"), "platform.publicAddresses"},
		{"link-local address", replace(k3sConfig, "198.51.100.1", "169.254.169.254"), "platform.publicAddresses"},
		{"loopback address", replace(k3sConfig, "198.51.100.1", "127.0.0.1"), "platform.publicAddresses"},
		{"unspecified address", replace(k3sConfig, "198.51.100.1", "0.0.0.0"), "platform.publicAddresses"},
		{"private IPv6 address", replace(k3sConfig, "2001:db8::10", "fd00::1"), "publicAddresses"},
		{"IPv4 written as IPv6", replace(k3sConfig, "2001:db8::10", "::ffff:192.0.2.10"), "publicAddresses"},
		{"IPv6 with a zone", replace(k3sConfig, "2001:db8::10", "2001:db8::10%eth0"), "publicAddresses"},
		{"missing kubeconfig file", replace(k3sConfig, "platform.kubeconfig", "absent.kubeconfig"), "platform.kubeconfigFile"},
		{"no values directory", replace(k3sConfig, "valuesDir: values\n", ""), "valuesDir"},
		{"values directory is a file", replace(k3sConfig, "valuesDir: values", "valuesDir: ssh.key"), "valuesDir"},
		{"no DNS token", replace(k3sConfig, "  dnsToken: file:dns.token\n", "  dnsToken: \"\"\n"), "secrets.dnsToken"},
		{"secret written inline", replace(k3sConfig, "file:dns.token", "inline-secret-value"), "secrets.dnsToken"},
		{"unknown secret scheme", replace(k3sConfig, "file:dns.token", "kms:inline-secret-value"), "secrets.dnsToken"},
		{"missing secret file", replace(k3sConfig, "file:dns.token", "file:absent"), "secrets.dnsToken"},
		{"unset secret variable", replace(k3sConfig, "file:dns.token", "env:MINERVA_TEST_UNSET"), "secrets.dnsToken"},
		{"missing pull token file", replace(existingConfig, "file:pull.token", "file:absent"), "secrets.registryPullToken"},
		{"no ACME email", replace(k3sConfig, "  email: ops@example.com\n", "  email: \"\"\n"), "acme.email"},
		{"ACME email without a domain", replace(k3sConfig, "ops@example.com", "ops"), "acme.email"},
		// Both go into manifests as plain text.
		{"ACME email with a newline", replace(k3sConfig, "email: ops@example.com", `email: "ops@example.com\n  x: y"`), "acme.email"},
		{"ACME server over plain HTTP", replace(k3sConfig, "email: ops@example.com", "email: ops@example.com\n  server: http://acme.example.com/directory"), "acme.server"},
		{"ACME server with a space", replace(k3sConfig, "email: ops@example.com", "email: ops@example.com\n  server: \"https://acme.example.com/a b\""), "acme.server"},
		{"no alert webhook", replace(k3sConfig, "  alertmanagerWebhook: file:webhook.url\n", ""), "secrets.alertmanagerWebhook"},
		{"alert webhook written inline", replace(k3sConfig, "file:webhook.url", "https://inline-secret-value"), "secrets.alertmanagerWebhook"},
		{"negative line", k3sConfig + "capacity: {capacityUnits: -1}\n", "capacity.capacityUnits"},
		{"placement above capacity", k3sConfig + "capacity: {placementUnits: 3, capacityUnits: 2}\n", "capacity.placementUnits"},
		{"function placement above capacity", k3sConfig + "capacity: {functionPlacement: 3, functionCapacity: 2}\n", "capacity.functionPlacement"},
		{"no admission mode", replace(k3sConfig, "  mode: manual", `  mode: ""`), "networkAdmission.mode"},
		{"manual with a hook", k3sConfig + "  hook: ssh.key\n", "networkAdmission.hook"},
		{"hook mode without a hook", replace(k3sConfig, "mode: manual", "mode: hook"), "networkAdmission.hook"},
		{"hook is not executable", replace(k3sConfig, "mode: manual", "mode: hook\n  hook: ssh.key"), "networkAdmission.hook"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)

			_, err := f.load(t, tc.yaml)

			if err == nil {
				t.Fatal("Load succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to name %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "inline-secret-value") {
				t.Errorf("error echoes what may be a secret: %v", err)
			}
		})
	}
}

func TestLoad_RejectsSecretFilesOthersCanRead(t *testing.T) {
	cases := map[string]string{
		"ssh.key":             "nodes[0].sshKeyFile",
		"platform.kubeconfig": "platform.kubeconfigFile",
		"dns.token":           "secrets.dnsToken",
	}
	for file, field := range cases {
		for _, mode := range []os.FileMode{0o640, 0o604, 0o620} {
			t.Run(file+" "+mode.String(), func(t *testing.T) {
				f := newFixture(t)
				f.write(t, filepath.Join(f.dir, file), "x", mode)

				_, err := f.load(t, k3sConfig)

				if err == nil || !strings.Contains(err.Error(), field) || !strings.Contains(err.Error(), "chmod 600") {
					t.Errorf("error = %v, want %s refused with a chmod 600 hint", err, field)
				}
			})
		}
	}
}

func TestLoad_ReportsEveryProblemAtOnce(t *testing.T) {
	f := newFixture(t)

	_, err := f.load(t, "id: W_3\narch: x86\n")

	if err == nil {
		t.Fatal("Load succeeded, want an error")
	}
	lines := strings.Split(err.Error(), "\n")
	for _, field := range []string{"id", "arch", "domain", "distribution", "platform.kubeconfigFile", "platform.domain", "publicAddresses", "platform.publicAddresses", "valuesDir", "secrets.dnsToken", "secrets.alertmanagerWebhook", "acme.email", "networkAdmission.mode"} {
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, field) }) {
			t.Errorf("no line names %q:\n%v", field, err)
		}
	}
}

func TestLoad_MissingConfigFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("Load succeeded, want an error")
	}
}

// The Platform connects to this URL, and the JWKS URL and the kubeconfigs are built from it
// (ADR-0147), so it must be a bare https origin.
func TestLoad_RequiresAnHTTPSOriginAsTheAPIServerURL(t *testing.T) {
	const line = "apiServerURL: https://api-w3.platform.example.com:6443\n"
	for name, value := range map[string]string{
		"left out":       "",
		"plain HTTP":     "apiServerURL: http://api-w3.example.com:6443\n",
		"no scheme":      "apiServerURL: api-w3.example.com:6443\n",
		"a path":         "apiServerURL: https://api-w3.example.com:6443/k8s\n",
		"a trailing /":   "apiServerURL: https://api-w3.example.com:6443/\n",
		"a query":        "apiServerURL: https://api-w3.example.com:6443?a=b\n",
		"credentials":    "apiServerURL: https://user:pass@api-w3.example.com:6443\n",
		"a second line":  "apiServerURL: \"https://api-w3.example.com\\nusers: []\"\n",
		"a port too big": "apiServerURL: https://api-w3.example.com:70000\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newFixture(t).load(t, strings.Replace(k3sConfig, line, value, 1))

			if err == nil || !strings.Contains(err.Error(), "apiServerURL") {
				t.Fatalf("err = %v, want apiServerURL refused", err)
			}
		})
	}
}

// replaceOnce panics on a config without old, so that a case cannot pass by changing nothing.
func replaceOnce(base, old, new string) string {
	if !strings.Contains(base, old) {
		panic("test setup: " + old)
	}
	return strings.Replace(base, old, new, 1)
}

func TestLoad_DedicatedDataClusters(t *testing.T) {
	with := replaceOnce(k3sConfig, "  publicAddresses: [198.51.100.1]\n", "  publicAddresses: [198.51.100.1]\n"+
		"  storage:\n    publicAddresses: [198.51.100.20]\n"+
		"  nats:\n    publicAddresses: [198.51.100.30]\n    kubeconfigFile: platform.kubeconfig\n")
	cfg, err := newFixture(t).load(t, with)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Platform.Storage == nil || cfg.Platform.Storage.PublicAddresses.List[0] != "198.51.100.20" {
		t.Errorf("storage = %+v", cfg.Platform.Storage)
	}
	if cfg.Platform.NATS == nil || !filepath.IsAbs(cfg.Platform.NATS.KubeconfigFile) {
		t.Errorf("nats = %+v", cfg.Platform.NATS)
	}
}

func TestLoad_RejectsInvalidDataClusters(t *testing.T) {
	for name, tc := range map[string]struct{ block, want string }{
		"no address":   {"  storage:\n    publicAddresses: none\n", "platform.storage.publicAddresses"},
		"nothing said": {"  nats: {}\n", "platform.nats.publicAddresses"},
		"a kubeconfig join would not use": {
			"  storage:\n    publicAddresses: [198.51.100.20]\n    kubeconfigFile: platform.kubeconfig\n",
			"platform.storage.kubeconfigFile"},
		"the old switch": {"  separateStorage: true\n", "separateStorage"},
	} {
		t.Run(name, func(t *testing.T) {
			with := replaceOnce(k3sConfig, "  publicAddresses: [198.51.100.1]\n", "  publicAddresses: [198.51.100.1]\n"+tc.block)
			_, err := newFixture(t).load(t, with)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}
