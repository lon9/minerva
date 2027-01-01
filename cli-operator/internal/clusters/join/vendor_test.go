package join

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestVendorCharts_FetchesOnlyWhatACheckoutLacks(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	upstream := "dependencies:\n  - {name: x, repository: https://charts.example.com}\n"
	write("deploy/helm/missing/Chart.yaml", upstream)
	write("deploy/helm/vendored/Chart.yaml", upstream)
	write("deploy/helm/vendored/charts/x-1.0.0.tgz", "archive")
	write("deploy/helm/local/Chart.yaml", "dependencies:\n  - {name: lib, repository: file://../lib}\n")
	var ran []string
	r := &run{opts: Options{RepoDir: root}, deps: Deps{Run: func(_ context.Context, c Command) error {
		ran = append(ran, c.Name+" "+strings.Join(c.Args, " "))
		return nil
	}}}

	if err := r.vendorCharts(context.Background(), []string{"missing", "vendored", "local"}); err != nil {
		t.Fatalf("vendorCharts: %v", err)
	}

	want := []string{
		"helm repo add --force-update minerva-missing https://charts.example.com",
		"helm dependency build " + filepath.Join(root, "deploy", "helm", "missing"),
	}
	if !slices.Equal(ran, want) {
		t.Errorf("ran = %v, want %v", ran, want)
	}
}
