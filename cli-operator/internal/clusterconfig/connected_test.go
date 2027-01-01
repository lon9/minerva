package clusterconfig

import (
	"path/filepath"
	"strings"
	"testing"
)

// connectedOnly is all that join reads of a cluster joined before.
const connectedOnly = `
id: w2
arch: amd64
domain: example.com
distribution: existing
kubeconfigFile: workload.kubeconfig
apiServerURL: https://api-w2.platform.example.com:6443
publicAddresses: [192.0.2.20]
valuesDir: values
`

// unusedAndBroken would each fail Load.
const unusedAndBroken = `
platform:
  kubeconfigFile: no-such.kubeconfig
acme:
  email: not-an-address
secrets:
  dnsToken: file:no-such.token
  alertmanagerWebhook: env:MINERVA_TEST_UNSET_WEBHOOK
capacity:
  placementUnits: -1
networkAdmission:
  mode: hook
  hook: no-such.sh
`

func (f fixture) loadConnected(t *testing.T, content string) (Connected, error) {
	t.Helper()
	path := filepath.Join(f.dir, "connected.yaml")
	f.write(t, path, content, 0o644)
	return LoadConnected(path)
}

func TestLoadConnected_ReadsOnlyWhatJoinUses(t *testing.T) {
	for name, content := range map[string]string{
		"those settings alone":              connectedOnly,
		"beside others that do not resolve": connectedOnly + unusedAndBroken,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			got, err := f.loadConnected(t, content)

			if err != nil {
				t.Fatalf("LoadConnected: %v", err)
			}
			if got.ID != "w2" || got.Arch != "amd64" || got.Domain != "example.com" || got.Distribution != DistributionExisting {
				t.Errorf("identity = %+v", got)
			}
			if got.APIServerURL != "https://api-w2.platform.example.com:6443" || len(got.PublicAddresses.List) != 1 {
				t.Errorf("endpoints = %+v", got)
			}
			if want := filepath.Join(f.dir, "workload.kubeconfig"); got.KubeconfigFile != want {
				t.Errorf("kubeconfigFile = %s, want %s", got.KubeconfigFile, want)
			}
			if want := filepath.Join(f.dir, "values"); got.ValuesDir != want {
				t.Errorf("valuesDir = %s, want %s", got.ValuesDir, want)
			}
		})
	}
}

func TestLoadConnected_RefusesWhatItUses(t *testing.T) {
	replace := func(old, new string) string { return strings.Replace(connectedOnly, old, new, 1) }
	tests := map[string]struct{ content, want string }{
		"the bundled cluster": {replace("id: w2", "id: default"), "id:"},
		"an architecture":     {replace("arch: amd64", "arch: mips"), "arch:"},
		"a domain":            {replace("domain: example.com", "domain: example"), "domain:"},
		"a distribution":      {replace("distribution: existing", "distribution: eks"), "distribution:"},
		"no kubeconfig":       {replace("kubeconfigFile: workload.kubeconfig", ""), "kubeconfigFile:"},
		"an apiserver URL":    {replace("https://api-w2", "http://api-w2"), "apiServerURL:"},
		"no addresses":        {replace("publicAddresses: [192.0.2.20]", ""), "publicAddresses:"},
		"a values directory":  {replace("valuesDir: values", "valuesDir: no-such"), "valuesDir:"},
		// A misspelled key stays an error, among the unused ones too.
		"a misspelled key": {connectedOnly + "secret:\n  dnsToken: x\n", "secret"},
		"an empty file":    {"", "empty"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			_, err := f.loadConnected(t, tt.content)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

func TestLoadConnected_RefusesAKubeconfigOthersCanRead(t *testing.T) {
	f := newFixture(t)
	f.write(t, filepath.Join(f.dir, "workload.kubeconfig"), "x", 0o644)

	_, err := f.loadConnected(t, connectedOnly)

	if err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("err = %v", err)
	}
}

// A k3s cluster joined before is reached with its kubeconfig too; what join
// needs of its nodes is of its own join only.
func TestLoadConnected_K3sNeedsItsKubeconfigAlone(t *testing.T) {
	f := newFixture(t)
	k3s := strings.Replace(connectedOnly, "distribution: existing", "distribution: k3s", 1)

	got, err := f.loadConnected(t, k3s)

	if err != nil || got.Distribution != DistributionK3s || got.KubeconfigFile == "" {
		t.Errorf("got %+v, %v", got, err)
	}
	_, err = f.loadConnected(t, strings.Replace(k3s, "kubeconfigFile: workload.kubeconfig\n", "", 1))
	if err == nil || !strings.Contains(err.Error(), "kubeconfigFile:") {
		t.Errorf("err = %v, want kubeconfigFile required", err)
	}
}
