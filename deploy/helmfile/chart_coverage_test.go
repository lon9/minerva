package helmfile

import (
	"os"
	"path/filepath"
	"testing"
)

// installedOutsideTheManifests lists the charts no releases*.tsv installs, each with how it gets
// installed instead. A chart left out of both is silently absent from every deployment, which is
// how the Hydra Admin API lost its NetworkPolicy.
var installedOutsideTheManifests = map[string]string{
	"backup-replicator":          "needs an off-cluster bucket and credentials: installed by hand (docs/guides/production-deployment-units.md)",
	"etcd-snapshot":              "needs an off-cluster bucket, once per cluster whose etcd you run: installed by hand (docs/guides/production-deployment-units.md)",
	"kube-cluster-token-renewer": "optional fallback for workload clusters that cannot trust the Platform's issuer (ADR-0097)",
	"operator-console":           "the Operator Console: not part of the dev stack, installed by the operator",
	"registry-cache":             "installed into a workload cluster after `clusters join` creates its Secret (ADR-0151)",
	"seaweedfs":                  "the S3 backend, a prerequisite installed before the helmfile (deploy/helm/seaweedfs/README.md)",
	"tenant-isolation-check":     "a `helm test` run against an existing Environment after the deployment (ADR-0081)",
}

func TestEveryChartIsInAManifestOrSaysHowItIsInstalled(t *testing.T) {
	// Arrange
	listed := map[string]bool{}
	for _, target := range Targets {
		raw, err := os.ReadFile(filepath.Join(repoRoot, target.Manifest))
		if err != nil {
			t.Fatal(err)
		}
		releases, err := ParseManifest(string(raw))
		if err != nil {
			t.Fatalf("%s: %v", target.Manifest, err)
		}
		for _, r := range releases {
			listed[r.Chart] = true
		}
	}
	// Directories without a Chart.yaml only hold tests.
	charts, err := filepath.Glob(filepath.Join(repoRoot, "deploy/helm/*/Chart.yaml"))
	if err != nil || len(charts) == 0 {
		t.Fatalf("no charts found: %v", err)
	}

	// Act & Assert
	found := map[string]bool{}
	for _, path := range charts {
		chart := filepath.Base(filepath.Dir(path))
		found[chart] = true
		_, excused := installedOutsideTheManifests[chart]
		switch {
		case !listed[chart] && !excused:
			t.Errorf("deploy/helm/%s is installed by no releases*.tsv: add it there, or say here how it gets installed", chart)
		case listed[chart] && excused:
			t.Errorf("deploy/helm/%s is listed in a manifest: drop it from installedOutsideTheManifests", chart)
		}
	}
	for chart := range installedOutsideTheManifests {
		if !found[chart] {
			t.Errorf("installedOutsideTheManifests names %q, which is not a chart", chart)
		}
	}
}
