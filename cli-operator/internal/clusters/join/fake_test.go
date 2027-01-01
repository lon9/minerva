package join_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// repoDir is this repository: the tests read the manifests join applies, so
// that a change to one of them is seen here.
const repoDir = "../../../.."

// world records every change join makes, in order.
type world struct {
	mu      sync.Mutex
	changes []string
}

func (w *world) record(format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changes = append(w.changes, fmt.Sprintf(format, args...))
}

func (w *world) index(substr string) int {
	return slices.IndexFunc(w.changes, func(c string) bool { return strings.Contains(c, substr) })
}

// fakeCluster keeps applied objects, and answers as if cert-manager and the
// controllers had acted on them at once.
type fakeCluster struct {
	name     string
	endpoint string
	world    *world
	objects  map[string]*unstructured.Unstructured
	managers map[string][]string
	// notReady names objects that never become ready.
	notReady map[string]bool
	// getErr is what every read fails with.
	getErr error
	// applyErr fails the apply of the object it names, and deleteErr its
	// deletion.
	applyErr, deleteErr map[string]error
	// keeps is a key that an apply of a Secret does not remove.
	keeps   string
	version int
	ca      string
	issuer  string
}

func newFakeCluster(w *world, name, endpoint string) *fakeCluster {
	return &fakeCluster{name: name, endpoint: endpoint, world: w, objects: map[string]*unstructured.Unstructured{},
		managers: map[string][]string{}, notReady: map[string]bool{}, applyErr: map[string]error{}, deleteErr: map[string]error{}, issuer: "https://" + name + ".issuer.test"}
}

func key(kind, namespace, name string) string { return kind + "/" + namespace + "/" + name }

func (c *fakeCluster) Endpoint() string { return c.endpoint }

func (c *fakeCluster) CAData() (string, error) { return c.ca, nil }

func (c *fakeCluster) Issuer(context.Context) (string, error) { return c.issuer, nil }

func (c *fakeCluster) List(ctx context.Context, apiVersion, kind, namespace string) ([]*unstructured.Unstructured, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	var out []*unstructured.Unstructured
	for k := range c.objects {
		if parts := strings.Split(k, "/"); parts[0] == kind && parts[1] == namespace {
			o, err := c.Get(ctx, apiVersion, kind, namespace, parts[2])
			if err != nil {
				return nil, err
			}
			out = append(out, o)
		}
	}
	return out, nil
}

func (c *fakeCluster) Apply(_ context.Context, manager string, obj *unstructured.Unstructured) error {
	k := key(obj.GetKind(), obj.GetNamespace(), obj.GetName())
	if err := c.applyErr[k]; err != nil {
		return err
	}
	c.world.record("%s apply %s", c.name, k)
	annotations, partial, _ := unstructured.NestedStringMap(obj.Object, "spec", "template", "metadata", "annotations")
	if live, ok := c.objects[k]; ok && obj.GetKind() == "Deployment" && partial {
		// As server-side apply does with an object that names only these.
		merged := live.DeepCopy()
		if err := unstructured.SetNestedStringMap(merged.Object, annotations, "spec", "template", "metadata", "annotations"); err != nil {
			return err
		}
		c.objects[k] = merged
	} else {
		next := obj.DeepCopy()
		if live, ok := c.objects[k]; ok && obj.GetKind() == "Secret" && c.keeps != "" {
			if value, held, _ := unstructured.NestedString(live.Object, "data", c.keeps); held {
				if err := unstructured.SetNestedField(next.Object, value, "data", c.keeps); err != nil {
					return err
				}
			}
		}
		if obj.GetKind() == "Secret" {
			// The resourceVersion moves only when the content does.
			live, ok := c.objects[k]
			if ok && reflect.DeepEqual(live.Object["data"], next.Object["data"]) {
				next.SetResourceVersion(live.GetResourceVersion())
			} else {
				c.version++
				next.SetResourceVersion(strconv.Itoa(c.version))
			}
		}
		c.objects[k] = next
	}
	c.managers[k] = append(c.managers[k], manager)
	return nil
}

func (c *fakeCluster) Delete(_ context.Context, _, kind, namespace, name string) error {
	k := key(kind, namespace, name)
	if err := c.deleteErr[k]; err != nil {
		return err
	}
	c.world.record("%s delete %s", c.name, k)
	delete(c.objects, k)
	return nil
}

func (c *fakeCluster) Create(_ context.Context, obj *unstructured.Unstructured) (bool, error) {
	k := key(obj.GetKind(), obj.GetNamespace(), obj.GetName())
	if _, ok := c.objects[k]; ok {
		return false, nil
	}
	c.world.record("%s create %s", c.name, k)
	c.objects[k] = obj.DeepCopy()
	return true, nil
}

func (c *fakeCluster) Get(_ context.Context, _, kind, namespace, name string) (*unstructured.Unstructured, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	k := key(kind, namespace, name)
	// What cert-manager would issue.
	if kind == "Secret" && (name == "minerva-workload-mtls" || strings.HasPrefix(name, "workload-client-w")) {
		if _, ok := c.objects[key("Certificate", namespace, name)]; ok {
			data := map[string]any{}
			for _, field := range []string{"tls.crt", "tls.key", "ca.crt"} {
				data[field] = base64.StdEncoding.EncodeToString([]byte(name + " " + field))
			}
			return &unstructured.Unstructured{Object: map[string]any{"data": data}}, nil
		}
	}
	obj, ok := c.objects[k]
	if !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: kind}, name)
	}
	out := obj.DeepCopy()
	status := "True"
	if c.notReady[k] {
		status = "False"
	}
	switch kind {
	case "Certificate":
		out.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": status}}}
	case "CustomResourceDefinition":
		out.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Established", "status": status}}}
	case "Deployment":
		available := int64(1)
		if c.notReady[k] {
			available = 0
		}
		out.Object["status"] = map[string]any{"observedGeneration": out.GetGeneration(), "replicas": int64(1), "updatedReplicas": int64(1), "availableReplicas": available}
	}
	return out, nil
}

// secretValue is a field of a Secret join wrote with stringData.
func (c *fakeCluster) secretValue(t *testing.T, namespace, name, field string) string {
	t.Helper()
	obj, ok := c.objects[key("Secret", namespace, name)]
	if !ok {
		t.Fatalf("%s has no Secret %s/%s", c.name, namespace, name)
	}
	value, _, err := unstructured.NestedString(obj.Object, "stringData", field)
	if err != nil {
		t.Fatal(err)
	}
	if value != "" {
		return value
	}
	encoded, _, _ := unstructured.NestedString(obj.Object, "data", field)
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(decoded)
}

const knativeCRDs = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: configurations.serving.knative.dev}
`

const knativeCore = `apiVersion: v1
kind: Namespace
metadata: {name: knative-serving}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: controller, namespace: knative-serving}
`

type fixture struct {
	cfg      clusterconfig.Config
	opts     join.Options
	deps     join.Deps
	world    *world
	platform *fakeCluster
	target   *fakeCluster
	commands []join.Command
	stdins   []string
	fail     map[string]error // by a substring of the command line
	fetched  []string
	log      strings.Builder
	iam      *fakeIAM
	// releaseValues is what `helm get values` prints, by namespace/release; a
	// release that is not in it is not installed.
	releaseValues map[string]string
	outputErr     error
	// connected are the clusters joined before, by kubeconfig.
	connected map[string]*fakeCluster
	// platformCA is what the Platform's Pods trust their apiserver by.
	platformCA string
	// syncIgnored makes a sync of an orchestrator change nothing.
	syncIgnored bool
	// registered is the registry before the join, and platformApplied the
	// generated layer the Platform was last applied with.
	registered      []*projectv1.ClusterInfo
	platformApplied string
	// awaited are the waits for the services to load their connections, and
	// awaitErr what they answer.
	awaited  []awaitedConnections
	awaitErr error
}

type awaitedConnections struct {
	services []verify.Service
	want     map[string]string
}

// registry is what project-admin lists: it registers the clusters of its
// values at its start.
func (f *fixture) registry(t *testing.T) []*projectv1.ClusterInfo {
	t.Helper()
	if f.platformApplied == "" {
		return f.registered
	}
	raw, err := os.ReadFile(filepath.Join(f.platformApplied, "project-admin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Clusters []struct {
			ID           string `yaml:"id"`
			Arch         string `yaml:"arch"`
			APIServerURL string `yaml:"api_server_url"`
			OIDCIssuer   string `yaml:"oidc_issuer"`
			JWKSURL      string `yaml:"jwks_url"`
		} `yaml:"clusters"`
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	var out []*projectv1.ClusterInfo
	for _, c := range values.Clusters {
		out = append(out, &projectv1.ClusterInfo{ClusterId: c.ID, Arch: c.Arch, State: "STANDBY",
			ApiServerUrl: c.APIServerURL, OidcIssuer: c.OIDCIssuer, JwksUrl: c.JWKSURL})
	}
	return out
}

type platformDeployment struct{ namespace, name, serviceAccount string }

// platformDeployments are the Deployments of the releases join applies on the
// Platform, found by their ServiceAccounts.
func platformDeployments(t *testing.T) []platformDeployment {
	t.Helper()
	out := []platformDeployment{{"project", "project-admin", "project-admin"}, {"iam", "iam-admin", "iam-admin"}}
	raw, err := os.ReadFile(filepath.Join(repoDir, "deploy/dev/cluster/stack-values/kube-clusters.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] != "#" {
			name := fields[0]
			if name == "function" {
				// The release's Deployment is not named after it.
				name = "function-admin"
			}
			out = append(out, platformDeployment{fields[1], name, fields[2]})
		}
	}
	if len(out) != 13 {
		t.Fatalf("deployments = %+v", out)
	}
	return out
}

func deployment(s platformDeployment) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"namespace": s.namespace, "name": s.name},
		"spec": map[string]any{"replicas": int64(1), "template": map[string]any{"spec": map[string]any{
			"serviceAccountName": s.serviceAccount,
		}}},
	}}
}

func testCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	for _, layer := range []string{"values/base", "values/shared"} {
		if err := os.MkdirAll(filepath.Join(dir, layer), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"dns.token": "dns-token\n", "webhook.url": "https://alerts.example.com/hook\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := &world{}
	f := &fixture{
		world:         w,
		iam:           newFakeIAM(w),
		releaseValues: map[string]string{},
		connected:     map[string]*fakeCluster{},
		registered:    []*projectv1.ClusterInfo{{ClusterId: "default", Arch: "amd64"}},
		platform:      newFakeCluster(w, "platform", "https://api-platform.platform.test:6443"),
		target:        newFakeCluster(w, "target", "https://api-w3.platform.test:6443"),
		fail:          map[string]error{},
		cfg: clusterconfig.Config{
			ID: "w3", Arch: "amd64", Domain: "tenants.test", Distribution: clusterconfig.DistributionExisting,
			KubeconfigFile: filepath.Join(dir, "target.kubeconfig"),
			APIServerURL:   "https://w3.from-the-platform.test:6443",
			Platform: clusterconfig.Platform{
				KubeconfigFile: filepath.Join(dir, "platform.kubeconfig"), Domain: "platform.test",
				PublicAddresses: clusterconfig.PublicAddresses{List: []string{"198.51.100.1"}},
			},
			PublicAddresses: clusterconfig.PublicAddresses{List: []string{"192.0.2.10"}},
			ValuesDir:       filepath.Join(dir, "values"),
			Secrets: clusterconfig.Secrets{
				DNSToken:            "file:" + filepath.Join(dir, "dns.token"),
				AlertmanagerWebhook: "file:" + filepath.Join(dir, "webhook.url"),
			},
			ACME:             clusterconfig.ACME{Email: "ops@example.com", Server: "https://acme.test/directory"},
			NetworkAdmission: clusterconfig.NetworkAdmission{Mode: clusterconfig.AdmissionManual},
		},
	}
	f.target.ca = testCA(t)
	for _, s := range platformDeployments(t) {
		f.platform.objects[key("Deployment", s.namespace, s.name)] = deployment(s)
	}
	runs := false
	f.opts = join.Options{
		AudiencePrefix: "minerva-workload-api",
		RepoDir:        repoDir, DefaultRunsWorkloads: &runs, NetworkAdmitted: true,
		PollInterval: time.Millisecond, WaitTimeout: 50 * time.Millisecond,
	}
	f.deps = join.Deps{
		ListClusters: func(context.Context) ([]*projectv1.ClusterInfo, error) {
			return f.registry(t), nil
		},
		Preflight: func(context.Context) preflight.Report {
			return preflight.Report{{Name: "cluster.trust", Status: preflight.StatusPass}}
		},
		Platform: func() (join.Cluster, error) { return f.platform, nil },
		Target:   func() (join.Cluster, error) { return f.target, nil },
		Connect: func(kubeconfig string) (join.Cluster, error) {
			if cluster, ok := f.connected[kubeconfig]; ok {
				return cluster, nil
			}
			return nil, errors.New("no such kubeconfig " + kubeconfig)
		},
		AwaitConnections: func(_ context.Context, services []verify.Service, want map[string]string) error {
			f.awaited = append(f.awaited, awaitedConnections{services, maps.Clone(want)})
			return f.awaitErr
		},
		Run: func(_ context.Context, command join.Command) error {
			stdin := ""
			if command.Stdin != nil {
				raw, err := io.ReadAll(command.Stdin)
				if err != nil {
					return err
				}
				stdin = string(raw)
			}
			f.commands = append(f.commands, command)
			f.stdins = append(f.stdins, stdin)
			line := command.Name + " " + strings.Join(command.Args, " ")
			for substr, err := range f.fail {
				if strings.Contains(line, substr) {
					return err
				}
			}
			if cluster, ok := f.connected[command.Env["KUBECONFIG"]]; ok {
				f.world.record("run %s sync", cluster.name)
				return f.syncOrchestrator(cluster, command.Env)
			}
			f.world.record("run %s", line)
			if strings.Contains(line, "name=orchestrator") {
				return f.syncOrchestrator(f.platform, command.Env)
			}
			if strings.Contains(line, "workload-cluster") {
				f.installWorkload()
				if err := f.renderJoiningOrchestrator(command.Env); err != nil {
					return err
				}
			}
			if strings.Contains(line, "platform-cluster") {
				// project-admin starts again with the generated list.
				f.platformApplied = command.Env["MINERVA_GENERATED_VALUES_DIR"]
			}
			return nil
		},
		Fetch: func(_ context.Context, url string) ([]byte, error) {
			f.fetched = append(f.fetched, url)
			switch {
			case strings.HasSuffix(url, "/serving-crds.yaml"):
				return []byte(knativeCRDs), nil
			case strings.HasSuffix(url, "/serving-core.yaml"):
				return []byte(knativeCore), nil
			}
			return nil, errors.New("unexpected URL " + url)
		},
		IAM: func(context.Context) (join.IAM, io.Closer, error) { return f.iam, io.NopCloser(nil), nil },
		Output: func(_ context.Context, command join.Command) ([]byte, error) {
			if command.Name == "helmfile" && slices.Contains(command.Args, "template") {
				rendered, err := renderOrchestrator(command.Env)
				if err != nil {
					return nil, err
				}
				return yaml.Marshal(rendered.Object)
			}
			if f.outputErr != nil {
				return nil, f.outputErr
			}
			if command.Name != "helm" || len(command.Args) < 7 || command.Args[0] != "get" || command.Env["KUBECONFIG"] != f.cfg.KubeconfigFile {
				return nil, fmt.Errorf("unexpected command %+v", command)
			}
			values, ok := f.releaseValues[command.Args[4]+"/"+command.Args[2]]
			if !ok {
				return nil, errors.New("helm: exit status 1: Error: release: not found")
			}
			return []byte(values), nil
		},
		Log: &f.log,
	}
	return f
}

func (f *fixture) syncOrchestrator(cluster *fakeCluster, env map[string]string) error {
	if f.syncIgnored {
		return nil
	}
	live, err := renderOrchestrator(env)
	if err != nil {
		return err
	}
	cluster.objects[key("Deployment", "paas-system", "orchestrator")] = live
	return nil
}

// renderJoiningOrchestrator gives the joining cluster's orchestrator what its
// values layers render, keeping the annotations as an upgrade does.
func (f *fixture) renderJoiningOrchestrator(env map[string]string) error {
	rendered, err := renderOrchestrator(env)
	if err != nil {
		return err
	}
	containers, _, err := unstructured.NestedSlice(rendered.Object, "spec", "template", "spec", "containers")
	if err != nil {
		return err
	}
	live := f.target.objects[key("Deployment", "paas-system", "orchestrator")]
	return unstructured.SetNestedSlice(live.Object, containers, "spec", "template", "spec", "containers")
}

func (f *fixture) run() join.Result {
	return join.Run(context.Background(), f.cfg, f.opts, f.deps)
}

func (f *fixture) command(substr string) (join.Command, string, bool) {
	for i, c := range f.commands {
		if strings.Contains(c.Name+" "+strings.Join(c.Args, " "), substr) {
			return c, f.stdins[i], true
		}
	}
	return join.Command{}, "", false
}

func checkNamed(t *testing.T, result join.Result, name string) preflight.Check {
	t.Helper()
	for _, c := range result.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, result.Checks)
	return preflight.Check{}
}
