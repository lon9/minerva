// Package storagecellchart guards the chart that registers one StorageCell
// (ADR-0148): the SeaweedFS storage-controller and storage-admin place Buckets
// in. The default cell's endpoints follow global.storage.internalS3Endpoint, so
// pointing Storage at another cluster stays one change.
package storagecellchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const sharedEndpoint = "https://s3.storage.example:8333"

var requiredSets = map[string]string{
	"publicS3Endpoint":                  "https://s3.example.com",
	"credentialsSecretRef.name":         "storage-cell-default",
	"credentialsSecretRef.namespace":    "storage",
	"global.storage.internalS3Endpoint": sharedEndpoint,
}

type cell struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		S3Endpoint           string `yaml:"s3Endpoint"`
		STSEndpoint          string `yaml:"stsEndpoint"`
		PublicS3Endpoint     string `yaml:"publicS3Endpoint"`
		State                string `yaml:"state"`
		Weight               int    `yaml:"weight"`
		CredentialsSecretRef struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"credentialsSecretRef"`
	} `yaml:"spec"`
}

func render(t *testing.T, sets map[string]string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	args := []string{"template", "storage-cell", ".", "--namespace", "paas-system"}
	for k, v := range sets {
		args = append(args, "--set-string", k+"="+v)
	}
	var out bytes.Buffer
	cmd := exec.Command("helm", args...)
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func with(extra map[string]string, drop ...string) map[string]string {
	out := map[string]string{}
	for k, v := range requiredSets {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	for _, k := range drop {
		delete(out, k)
	}
	return out
}

func renderCell(t *testing.T, sets map[string]string) cell {
	t.Helper()
	out, err := render(t, sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var c cell
	if err := yaml.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	return c
}

// The default cell is named default (what Bucket.status.cell holds) and reads its endpoints from
// the shared value; S3 and STS share one entrance, so STS follows S3 unless it is set.
func TestDefaultCellFollowsTheSharedEndpoint(t *testing.T) {
	c := renderCell(t, with(nil))

	if c.Kind != "StorageCell" || c.Metadata.Name != "default" {
		t.Fatalf("got %s/%s, want StorageCell/default", c.Kind, c.Metadata.Name)
	}
	if c.Metadata.Namespace != "" {
		t.Errorf("a StorageCell is cluster-scoped, got namespace %q", c.Metadata.Namespace)
	}
	if c.Spec.S3Endpoint != sharedEndpoint || c.Spec.STSEndpoint != sharedEndpoint {
		t.Errorf("endpoints = %q / %q, want both %q", c.Spec.S3Endpoint, c.Spec.STSEndpoint, sharedEndpoint)
	}
	if c.Spec.PublicS3Endpoint != "https://s3.example.com" {
		t.Errorf("publicS3Endpoint = %q", c.Spec.PublicS3Endpoint)
	}
	if c.Spec.State != "Active" || c.Spec.Weight != 1 {
		t.Errorf("state/weight = %q/%d, want Active/1", c.Spec.State, c.Spec.Weight)
	}
	ref := c.Spec.CredentialsSecretRef
	if ref.Name != "storage-cell-default" || ref.Namespace != "storage" {
		t.Errorf("credentialsSecretRef = %+v", ref)
	}
}

// A value set on the chart wins over the shared one.
func TestOwnEndpointsWinOverTheSharedOne(t *testing.T) {
	c := renderCell(t, with(map[string]string{
		"s3Endpoint":  "http://own-s3:8333",
		"stsEndpoint": "http://own-sts:8333",
	}))
	if c.Spec.S3Endpoint != "http://own-s3:8333" || c.Spec.STSEndpoint != "http://own-sts:8333" {
		t.Errorf("endpoints = %q / %q", c.Spec.S3Endpoint, c.Spec.STSEndpoint)
	}
}

// With only s3Endpoint set, STS follows it rather than the shared value.
func TestSTSFollowsTheOwnS3Endpoint(t *testing.T) {
	c := renderCell(t, with(map[string]string{"s3Endpoint": "http://own-s3:8333"}))
	if c.Spec.STSEndpoint != "http://own-s3:8333" {
		t.Errorf("stsEndpoint = %q, want it to follow s3Endpoint", c.Spec.STSEndpoint)
	}
}

func TestRequiredValues(t *testing.T) {
	for _, tc := range []struct {
		drop string
		want string
	}{
		{"publicS3Endpoint", "publicS3Endpoint is required"},
		{"credentialsSecretRef.name", "credentialsSecretRef.name is required"},
		{"credentialsSecretRef.namespace", "credentialsSecretRef.namespace is required"},
		{"global.storage.internalS3Endpoint", "s3Endpoint is required"},
	} {
		t.Run(tc.drop, func(t *testing.T) {
			out, err := render(t, with(nil, tc.drop))
			if err == nil {
				t.Fatalf("rendered without %s:\n%s", tc.drop, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("error does not say %q:\n%s", tc.want, out)
			}
		})
	}
}
