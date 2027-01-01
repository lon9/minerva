package clustervalues

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestPlanJoin_AddsTheJoiningClusterFromItsConfig(t *testing.T) {
	dir := valuesDir(t, "w2")
	cfg := joinedConfig(dir)
	cfg.Platform.PublicAddresses = addresses("198.51.100.1")

	cfg.PublicAddresses = addresses("192.0.2.9")

	// w1 is registered by an earlier run of join and has no file yet: the config speaks for it.
	plan, err := PlanJoin(cfg, registered("default", "w1", "w2"), nil)

	if err != nil {
		t.Fatalf("PlanJoin: %v", err)
	}
	if plan.NewPlatform != nil {
		t.Errorf("new platform file = %+v, want the existing one kept", plan.NewPlatform)
	}
	joining := plan.Inventory.Clusters["w1"]
	if joining.TenantDomain != "tenants.test" || joining.PublicAddresses.List[0] != "192.0.2.9" {
		t.Errorf("joining = %+v", joining)
	}
	if got := len(plan.Inventory.EgressPortLimits()); got != 3 {
		t.Errorf("limits = %d, want the Platform's, w2's and w1's", got)
	}
}

func TestPlanJoin_RefusesADirectoryThatLacksARegisteredCluster(t *testing.T) {
	cfg := joinedConfig(valuesDir(t))
	cfg.Platform.PublicAddresses = addresses("198.51.100.1")

	_, err := PlanJoin(cfg, registered("w2", "w3"), nil)

	if err == nil || !strings.Contains(err.Error(), "w2") || !strings.Contains(err.Error(), "w3") {
		t.Fatalf("err = %v, want both missing clusters named", err)
	}
}

func TestPlanJoin_TheFirstPlatformFileIsPlannedButNotWritten(t *testing.T) {
	dir := t.TempDir()

	plan, err := PlanJoin(joinedConfig(dir), registered("default"), boolPointer(true))

	if err != nil {
		t.Fatalf("PlanJoin: %v", err)
	}
	if plan.NewPlatform == nil || !*plan.NewPlatform.DefaultRunsWorkloads || plan.NewPlatform.Domain != "platform.test" {
		t.Errorf("new platform file = %+v", plan.NewPlatform)
	}
	if _, err := os.Stat(filepath.Join(dir, "platform")); !os.IsNotExist(err) {
		t.Errorf("planning wrote to the directory: %v", err)
	}
}

func TestPlanJoin_WithoutAPlatformFileNeedsToKnowAboutDefault(t *testing.T) {
	_, err := PlanJoin(joinedConfig(t.TempDir()), registered("default"), nil)

	if err == nil || !strings.Contains(err.Error(), "--default-runs-workloads") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlanJoin_RefusesAConfigThatDiffersFromThePlatformFile(t *testing.T) {
	cfg := joinedConfig(valuesDir(t))

	_, err := PlanJoin(cfg, registered("default"), nil)

	if err == nil || !strings.Contains(err.Error(), "publicAddresses") {
		t.Fatalf("err = %v, want the difference named", err)
	}
}

// What the run would register must not move a registered cluster, share an
// address with another, or drain a cluster that Projects are on.
func TestPlanJoin_RefusesWhatWouldChangeARegistration(t *testing.T) {
	info := func(id, url string) *projectv1.ClusterInfo {
		return &projectv1.ClusterInfo{ClusterId: id, ApiServerUrl: url}
	}
	for name, tt := range map[string]struct {
		registered []*projectv1.ClusterInfo
		runs       bool
		want       string
	}{
		"another apiServerURL": {[]*projectv1.ClusterInfo{info("w1", "https://other.test:6443")}, false, "https://other.test:6443"},
		"another jwks_url": {[]*projectv1.ClusterInfo{{ClusterId: "w1", ApiServerUrl: "https://api-w1.test:6443",
			JwksUrl: "http://proxy.test/openid/v1/jwks"}}, false, "http://proxy.test/openid/v1/jwks"},
		"the URL of another cluster": {[]*projectv1.ClusterInfo{info("default", "https://api-w1.test:6443")}, true, "default"},
		"default has reservations": {[]*projectv1.ClusterInfo{{ClusterId: "default", ReservedUnits: 3}}, false,
			"defaultRunsWorkloads"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := joinedConfig(t.TempDir())

			_, err := PlanJoin(cfg, tt.registered, boolPointer(tt.runs))

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to name %q", err, tt.want)
			}
		})
	}
}

func TestPlanJoin_ARerunWithTheRegisteredValuesPasses(t *testing.T) {
	cfg := joinedConfig(t.TempDir())
	registered := []*projectv1.ClusterInfo{
		{ClusterId: "default", ReservedUnits: 3},
		{ClusterId: "w1", ApiServerUrl: cfg.APIServerURL, JwksUrl: cfg.APIServerURL + "/openid/v1/jwks"},
	}

	plan, err := PlanJoin(cfg, registered, boolPointer(true))

	if err != nil {
		t.Fatalf("PlanJoin: %v", err)
	}
	if got := plan.Inventory.Clusters["w1"].APIServerURL; got != cfg.APIServerURL {
		t.Errorf("apiServerURL = %q", got)
	}
	if len(plan.Registered) != 2 {
		t.Errorf("registered = %v", plan.Registered)
	}
}
