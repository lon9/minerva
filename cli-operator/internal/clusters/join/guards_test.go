package join_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// join must not change anything while one of these does not hold.
func TestRun_AGuardThatFailsLeavesEverythingAsItWas(t *testing.T) {
	cases := []struct {
		name    string
		guard   string
		want    string
		breakIt func(t *testing.T, f *fixture)
	}{
		{"not the repository", "guard.repository", "--repo", func(t *testing.T, f *fixture) {
			f.opts.RepoDir = t.TempDir()
		}},
		{"no base layer", "guard.values-layers", "base", func(t *testing.T, f *fixture) {
			if err := os.Remove(filepath.Join(f.cfg.ValuesDir, "base")); err != nil {
				t.Fatal(err)
			}
		}},
		{"no shared layer", "guard.values-layers", "shared", func(t *testing.T, f *fixture) {
			if err := os.Remove(filepath.Join(f.cfg.ValuesDir, "shared")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a webhook that is no URL", "guard.secrets", "alertmanagerWebhook", func(t *testing.T, f *fixture) {
			t.Setenv("MINERVA_TEST_JOIN_WEBHOOK", "inline-secret-value")
			f.cfg.Secrets.AlertmanagerWebhook = "env:MINERVA_TEST_JOIN_WEBHOOK"
		}},
		{"a failed preflight", "guard.preflight", "cluster.trust", func(_ *testing.T, f *fixture) {
			f.deps.Preflight = func(context.Context) preflight.Report {
				return preflight.Report{{Name: "cluster.trust", Status: preflight.StatusFail, Detail: "refused"}}
			}
		}},
		{"an unreadable registry", "guard.values", "unavailable", func(_ *testing.T, f *fixture) {
			f.deps.ListClusters = func(context.Context) ([]*projectv1.ClusterInfo, error) {
				return nil, errors.New("unavailable")
			}
		}},
		{"a registered cluster the directory lacks", "guard.values", "w2", func(_ *testing.T, f *fixture) {
			f.deps.ListClusters = func(context.Context) ([]*projectv1.ClusterInfo, error) {
				return []*projectv1.ClusterInfo{{ClusterId: "w2", Arch: "amd64", State: "ACTIVE"}}, nil
			}
		}},
		{"no answer about default", "guard.values", "--default-runs-workloads", func(_ *testing.T, f *fixture) {
			f.opts.DefaultRunsWorkloads = nil
		}},
		{"an apiserver that is no https URL", "guard.endpoints", "https", func(_ *testing.T, f *fixture) {
			f.target.endpoint = "http://api-w3.platform.test"
		}},
		{"no kubeconfig for the Platform", "guard.endpoints", "no kubeconfig", func(_ *testing.T, f *fixture) {
			f.deps.Platform = func() (join.Cluster, error) { return nil, errors.New("no kubeconfig") }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.breakIt(t, f)
			before := filesUnder(t, f.cfg.ValuesDir)

			result := f.run()

			check := checkNamed(t, result, tc.guard)
			if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, tc.want) {
				t.Errorf("%s = %+v, want a failure naming %q", tc.guard, check, tc.want)
			}
			if result.Err() == nil || !strings.Contains(result.Err().Error(), tc.guard) {
				t.Errorf("Err = %v, want it to name %s", result.Err(), tc.guard)
			}
			if len(f.world.changes) != 0 || len(f.commands) != 0 || len(f.fetched) != 0 {
				t.Errorf("changes = %v, commands = %v, fetched = %v, want none", f.world.changes, f.commands, f.fetched)
			}
			if after := filesUnder(t, f.cfg.ValuesDir); len(after) != len(before) {
				t.Errorf("values directory changed: %v", after)
			}
			for _, c := range result.Checks {
				if strings.Contains(c.Detail, "inline-secret-value") {
					t.Errorf("%s echoes a secret: %s", c.Name, c.Detail)
				}
			}
		})
	}
}
