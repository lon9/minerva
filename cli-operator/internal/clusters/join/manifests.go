package join

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// The files of the repository that join reads, relative to its root.
const (
	workloadHelmfile = "deploy/helmfile/workload-cluster.yaml.gotmpl"
	// sharedHelmfile is what a Platform cluster that runs workloads too is
	// installed with.
	sharedHelmfile      = "deploy/helmfile/helmfile.yaml.gotmpl"
	versionsFile        = "deploy/dev/cluster/versions.env"
	workloadReleases    = "deploy/dev/cluster/stack-values/releases-workload.tsv"
	kubeClusterReleases = "deploy/dev/cluster/stack-values/kube-clusters.tsv"
	certManagerValues   = "deploy/cluster/cert-manager/values.yaml"
	mtlsManifest        = "deploy/cluster/cert-manager/workload-mtls.yaml"
	wildcardIssuer      = "deploy/cluster/cert-manager/apps-clusterissuer.yaml"
	wildcardCertificate = "deploy/cluster/cert-manager/apps-wildcard-certificate.yaml"
	customDomainsIssuer = "deploy/cluster/cert-manager/custom-domains-clusterissuer.yaml"
	knativeSettings     = "deploy/cluster/knative/"
)

func (r *run) repoPath(name string) string {
	return filepath.Join(r.opts.RepoDir, filepath.FromSlash(name))
}

func (r *run) repoFS() fs.FS { return os.DirFS(r.opts.RepoDir) }

func (r *run) readRepo(name string) (string, error) {
	raw, err := os.ReadFile(r.repoPath(name))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", name, err)
	}
	return string(raw), nil
}

// version reads one pinned version from versions.env.
func (r *run) version(name string) (string, error) {
	content, err := r.readRepo(versionsFile)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(content, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), name+"="); ok && value != "" {
			return value, nil
		}
	}
	return "", fmt.Errorf("%s has no %s", versionsFile, name)
}

// column reads one column of a release manifest of the dev stack.
func (r *run) column(manifest string, i int) ([]string, error) {
	content, err := r.readRepo(manifest)
	if err != nil {
		return nil, err
	}
	var values []string
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(fields) <= i {
			return nil, fmt.Errorf("%s: %q has no column %d", manifest, line, i+1)
		}
		values = append(values, fields[i])
	}
	return values, nil
}

// template reads a manifest of the repository with each old replaced by the
// new that follows it. An old that is not there is an error: the manifest has
// changed under join.
func (r *run) template(name string, oldNew ...string) ([]*unstructured.Unstructured, error) {
	content, err := r.readRepo(name)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(oldNew); i += 2 {
		if !strings.Contains(content, oldNew[i]) {
			return nil, fmt.Errorf("%s no longer contains %q", name, oldNew[i])
		}
	}
	objects, err := decodeManifests([]byte(strings.NewReplacer(oldNew...).Replace(content)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return objects, nil
}

// decodeManifests reads the documents of a YAML stream.
func decodeManifests(raw []byte) ([]*unstructured.Unstructured, error) {
	decoder := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	var objects []*unstructured.Unstructured
	for {
		var document runtime.RawExtension
		if err := decoder.Decode(&document); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode a manifest: %w", err)
		}
		// A document of comments only.
		if body := bytes.TrimSpace(document.Raw); len(body) == 0 || string(body) == "null" {
			continue
		}
		object := &unstructured.Unstructured{}
		if err := object.UnmarshalJSON(document.Raw); err != nil {
			return nil, fmt.Errorf("decode a manifest: %w", err)
		}
		objects = append(objects, object)
	}
	if len(objects) == 0 {
		return nil, errors.New("the manifest holds no object")
	}
	return objects, nil
}

func object(apiVersion, kind, namespace, name string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{}}
	o.SetAPIVersion(apiVersion)
	o.SetKind(kind)
	o.SetNamespace(namespace)
	o.SetName(name)
	return o
}

func namespaceObject(name string) *unstructured.Unstructured {
	return object("v1", "Namespace", "", name)
}

func secretObject(namespace, name string, data map[string]string) *unstructured.Unstructured {
	encoded := map[string]any{}
	for key, value := range data {
		encoded[key] = base64.StdEncoding.EncodeToString([]byte(value))
	}
	o := object("v1", "Secret", namespace, name)
	o.Object["type"] = "Opaque"
	o.Object["data"] = encoded
	return o
}

func configMapObject(namespace, name string, data map[string]string) *unstructured.Unstructured {
	values := map[string]any{}
	for key, value := range data {
		values[key] = value
	}
	o := object("v1", "ConfigMap", namespace, name)
	o.Object["data"] = values
	return o
}
