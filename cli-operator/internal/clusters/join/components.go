package join

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
)

// components writes the cluster's generated values and applies the workload
// helmfile. The releases that wait for their client are not waited for
// (deploy/helmfile).
func (r *run) components(ctx context.Context) (string, error) {
	if err := r.writeValues(); err != nil {
		return "", err
	}
	charts, err := r.column(workloadReleases, 1)
	if err != nil {
		return "", err
	}
	if err := r.vendorCharts(ctx, charts); err != nil {
		return "", err
	}
	r.logf("applying the workload helmfile")
	err = r.deps.Run(ctx, Command{
		Name: "helmfile",
		Args: []string{"-f", r.repoPath(workloadHelmfile), "sync"},
		Env:  r.helmfileEnv(r.cfg.KubeconfigFile, r.cfg.ID),
	})
	if err != nil {
		return "", fmt.Errorf("helmfile sync: %w", err)
	}
	return "the workload helmfile is applied", nil
}

// helmfileEnv points a helmfile at a cluster and at the layers of its values,
// which for the Platform and a workload cluster are laid out the same.
func (r *run) helmfileEnv(kubeconfig, dir string) map[string]string {
	layer := func(parts ...string) string { return filepath.Join(slices.Concat([]string{r.cfg.ValuesDir}, parts)...) }
	return map[string]string{
		"KUBECONFIG":                   kubeconfig,
		"MINERVA_BASE_VALUES_DIR":      layer("base"),
		"MINERVA_VALUES_DIR":           layer("shared"),
		"MINERVA_GENERATED_VALUES_DIR": clustervalues.GeneratedDir(r.cfg.ValuesDir, dir),
		"MINERVA_CLUSTER_VALUES_DIR":   layer(dir, "values"),
		"MINERVA_BOOTSTRAP_VALUES_DIR": layer(dir, "bootstrap"),
	}
}

// writeValues replaces the cluster's generated layer, and records the
// Platform's file on the first join.
func (r *run) writeValues() error {
	if r.plan.NewPlatform != nil {
		if err := clustervalues.WritePlatformConnection(r.cfg.ValuesDir, *r.plan.NewPlatform); err != nil {
			return err
		}
	}
	input := clustervalues.FromConfig(r.cfg)
	input.EgressPortLimits = r.plan.Inventory.EgressPortLimits()
	files, err := clustervalues.Render(input)
	if err != nil {
		return err
	}
	return clustervalues.WriteGenerated(r.cfg.ValuesDir, r.cfg.ID, files)
}

// vendorCharts fetches the upstream charts that our wrapper charts depend on
// and a checkout does not hold.
func (r *run) vendorCharts(ctx context.Context, charts []string) error {
	for _, chart := range charts {
		dir := path.Join("deploy/helm", chart)
		archives, err := fs.Glob(r.repoFS(), path.Join(dir, "charts", "*.tgz"))
		if err != nil {
			return err
		}
		if len(archives) > 0 {
			continue
		}
		repositories, err := r.dependencyRepositories(path.Join(dir, "Chart.yaml"))
		if err != nil {
			return err
		}
		if len(repositories) == 0 {
			continue
		}
		for _, repository := range repositories {
			add := Command{Name: "helm", Args: []string{"repo", "add", "--force-update", "minerva-" + chart, repository}}
			if err := r.deps.Run(ctx, add); err != nil {
				return fmt.Errorf("add the repository of %s: %w", chart, err)
			}
		}
		if err := r.deps.Run(ctx, Command{Name: "helm", Args: []string{"dependency", "build", r.repoPath(dir)}}); err != nil {
			return fmt.Errorf("fetch the dependencies of %s: %w", chart, err)
		}
	}
	return nil
}

// dependencyRepositories are the chart repositories a Chart.yaml names; local
// dependencies (file://) need none.
func (r *run) dependencyRepositories(name string) ([]string, error) {
	content, err := r.readRepo(name)
	if err != nil {
		return nil, err
	}
	var chart struct {
		Dependencies []struct {
			Repository string `yaml:"repository"`
		} `yaml:"dependencies"`
	}
	if err := yaml.Unmarshal([]byte(content), &chart); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var repositories []string
	for _, d := range chart.Dependencies {
		if strings.HasPrefix(d.Repository, "https://") {
			repositories = append(repositories, d.Repository)
		}
	}
	return repositories, nil
}
