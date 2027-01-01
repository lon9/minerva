// Package zotchart holds the Helm chart that deploys zot, the OCI registry
// behind the Container Registry service (docs/design/container-registry-design.md,
// ADR-0073, ADR-0093), and tests that guard its wiring: bearer-only auth, blobs
// on S3 with only emptyDir locally, and S3 credentials supplied by the loopback
// registry-s3-credentials native sidecar instead of a static key.
package zotchart

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository":                            "ghcr.io/project-zot/zot",
	"image.tag":                                   "v2.1.24",
	"credentialsSidecar.image.repository":         "registry.example/minerva/registry-s3-credentials",
	"credentialsSidecar.image.tag":                "v0.0.1",
	"credentialsSidecar.storagePlatformAdminAddr": "storage-admin.storage.svc:8102",
	"credentialsSidecar.hydra.tokenURL":           "http://hydra-public.paas-iam.svc:4444/oauth2/token",
	"token.realm":                                 "https://registry.minerva.example/token",
	"token.service":                               "registry.minerva.example",
	"s3.regionEndpoint":                           "http://seaweedfs-s3.paas-storage.svc:8333",
}

type envVar struct {
	Name      string `yaml:"name"`
	Value     string `yaml:"value"`
	ValueFrom *struct {
		SecretKeyRef *struct {
			Name string `yaml:"name"`
			Key  string `yaml:"key"`
		} `yaml:"secretKeyRef"`
	} `yaml:"valueFrom"`
}

type container struct {
	Name          string   `yaml:"name"`
	Image         string   `yaml:"image"`
	Args          []string `yaml:"args"`
	RestartPolicy string   `yaml:"restartPolicy"`
	Env           []envVar `yaml:"env"`
	StartupProbe  struct {
		Exec *struct {
			Command []string `yaml:"command"`
		} `yaml:"exec"`
	} `yaml:"startupProbe"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

type k8sObject struct {
	Kind     string            `yaml:"kind"`
	Data     map[string]string `yaml:"data"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Replicas                 int    `yaml:"replicas"`
		ServiceName              string `yaml:"serviceName"`
		ClusterIP                string `yaml:"clusterIP"`
		PublishNotReadyAddresses bool   `yaml:"publishNotReadyAddresses"`
		PodSelector              struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
		Ingress []struct {
			From []struct {
				NamespaceSelector struct {
					MatchLabels      map[string]string `yaml:"matchLabels"`
					MatchExpressions []struct {
						Key      string `yaml:"key"`
						Operator string `yaml:"operator"`
					} `yaml:"matchExpressions"`
				} `yaml:"namespaceSelector"`
				PodSelector struct {
					MatchLabels      map[string]string `yaml:"matchLabels"`
					MatchExpressions []struct {
						Key      string `yaml:"key"`
						Operator string `yaml:"operator"`
					} `yaml:"matchExpressions"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
		} `yaml:"ingress"`
		Ports []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Spec struct {
				AutomountServiceAccountToken *bool       `yaml:"automountServiceAccountToken"`
				InitContainers               []container `yaml:"initContainers"`
				Containers                   []container `yaml:"containers"`
				Volumes                      []struct {
					Name     string    `yaml:"name"`
					EmptyDir *struct{} `yaml:"emptyDir"`
					Secret   *struct {
						SecretName string `yaml:"secretName"`
					} `yaml:"secret"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "zot", ".", "--namespace", "registry"}
	for k, v := range sets {
		args = append(args, "--set", k+"="+v)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func setsWith(extra map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range requiredSets {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func render(t *testing.T, sets map[string]string) []k8sObject {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var objs []k8sObject
	for _, doc := range strings.Split(out, "\n---") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var o k8sObject
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatalf("unmarshal %q: %v", doc, err)
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(t *testing.T, objs []k8sObject, kind string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind {
			return o
		}
	}
	t.Fatalf("no %s rendered", kind)
	return k8sObject{}
}

func has(objs []k8sObject, kind string) bool {
	for _, o := range objs {
		if o.Kind == kind {
			return true
		}
	}
	return false
}

func zotConfig(t *testing.T, sets map[string]string) map[string]any {
	t.Helper()
	raw, ok := find(t, render(t, sets), "ConfigMap").Data["config.json"]
	if !ok {
		t.Fatal("ConfigMap has no config.json")
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("config.json is not valid JSON: %v", err)
	}
	return cfg
}

func object(t *testing.T, m map[string]any, keys ...string) map[string]any {
	t.Helper()
	cur := m
	for _, k := range keys {
		next, ok := cur[k].(map[string]any)
		if !ok {
			t.Fatalf("config.json is missing object %q", strings.Join(keys, "."))
		}
		cur = next
	}
	return cur
}

func envByName(c container, name string) (envVar, bool) {
	for _, e := range c.Env {
		if e.Name == name {
			return e, true
		}
	}
	return envVar{}, false
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for name := range requiredSets {
		t.Run(name, func(t *testing.T) {
			// Arrange
			sets := setsWith(nil)
			delete(sets, name)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("helm template succeeded without %s", name)
			}
			if !strings.Contains(out, name) {
				t.Errorf("error does not name %s: %s", name, out)
			}
		})
	}
}

func TestConfigRequiresBearerAuthWithNoHtpasswdOrAnonymousAccess(t *testing.T) {
	// Arrange
	cfg := zotConfig(t, setsWith(nil))

	// Act
	httpCfg := object(t, cfg, "http")
	auth := object(t, cfg, "http", "auth")
	bearer := object(t, cfg, "http", "auth", "bearer")

	// Assert
	if bearer["realm"] != "https://registry.minerva.example/token" || bearer["service"] != "registry.minerva.example" {
		t.Errorf("bearer realm/service = %v / %v, want the values set", bearer["realm"], bearer["service"])
	}
	if s, _ := bearer["cert"].(string); s == "" {
		t.Error("http.auth.bearer.cert is empty")
	}
	if _, ok := auth["htpasswd"]; ok {
		t.Error("http.auth.htpasswd is set; zot cannot combine it with bearer (ADR-0073 Phase 0)")
	}
	if _, ok := httpCfg["accessControl"]; ok {
		t.Error("http.accessControl is set; access is decided by the token's access claim alone")
	}
}

func TestConfigAcceptsDockerV2ManifestsForBuildpacksImages(t *testing.T) {
	// Arrange
	cfg := zotConfig(t, setsWith(nil))

	// Act
	compat, _ := object(t, cfg, "http")["compat"].([]any)

	// Assert
	for _, c := range compat {
		if c == "docker2s2" {
			return
		}
	}
	t.Errorf("http.compat = %v, want it to contain docker2s2", compat)
}

func TestConfigStoresBlobsOnS3WithDedupeOffAndNoStaticKey(t *testing.T) {
	// Arrange
	cfg := zotConfig(t, setsWith(nil))

	// Act
	storage := object(t, cfg, "storage")
	driver := object(t, cfg, "storage", "storageDriver")

	// Assert
	if storage["dedupe"] != false {
		t.Errorf("storage.dedupe = %v, want false (true needs a remote cache DB)", storage["dedupe"])
	}
	if driver["name"] != "s3" || driver["forcepathstyle"] != true {
		t.Errorf("storageDriver = %v, want s3 with forcepathstyle", driver)
	}
	if driver["bucket"] != "sys-registry-blobs" {
		t.Errorf("bucket = %v, want sys-registry-blobs (ADR-0092)", driver["bucket"])
	}
	if driver["regionendpoint"] != requiredSets["s3.regionEndpoint"] {
		t.Errorf("regionendpoint = %v, want %s", driver["regionendpoint"], requiredSets["s3.regionEndpoint"])
	}
	for _, key := range []string{"accesskey", "secretkey"} {
		if _, ok := driver[key]; ok {
			t.Errorf("storageDriver.%s is set; credentials come from the sidecar (ADR-0093)", key)
		}
	}
}

func TestKeepsLocalStateOnEmptyDirWithoutPVC(t *testing.T) {
	// Arrange
	objs := render(t, setsWith(nil))

	// Act
	pod := find(t, objs, "Deployment").Spec.Template.Spec
	var hasEmptyDir bool
	for _, v := range pod.Volumes {
		hasEmptyDir = hasEmptyDir || v.EmptyDir != nil
	}

	// Assert
	if !hasEmptyDir {
		t.Error("no emptyDir volume for rootDirectory")
	}
	if has(objs, "PersistentVolumeClaim") {
		t.Error("a PVC is rendered; state rebuilds from S3")
	}
}

func TestTakesS3CredentialsFromTheLoopbackSidecarOnly(t *testing.T) {
	// Arrange
	pod := find(t, render(t, setsWith(nil)), "Deployment").Spec.Template.Spec

	// Act
	if len(pod.Containers) != 1 {
		t.Fatalf("containers = %d, want 1 (the sidecar is a native sidecar in initContainers)", len(pod.Containers))
	}
	zot := pod.Containers[0]
	uri, hasURI := envByName(zot, "AWS_CONTAINER_CREDENTIALS_FULL_URI")

	// Assert
	if !hasURI || uri.Value != "http://127.0.0.1:8080/credentials" {
		t.Errorf("AWS_CONTAINER_CREDENTIALS_FULL_URI = %q (set=%v), want http://127.0.0.1:8080/credentials", uri.Value, hasURI)
	}
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
		if _, ok := envByName(zot, name); ok {
			t.Errorf("zot has env %s; static keys cannot be renewed (ADR-0093)", name)
		}
	}
}

func TestRunsTheCredentialSidecarAsANativeSidecarWithAnExecStartupProbe(t *testing.T) {
	// Arrange
	pod := find(t, render(t, setsWith(nil)), "Deployment").Spec.Template.Spec

	// Act
	if len(pod.InitContainers) != 1 || pod.InitContainers[0].Name != "registry-s3-credentials" {
		t.Fatalf("initContainers = %+v, want exactly registry-s3-credentials", pod.InitContainers)
	}
	sidecar := pod.InitContainers[0]

	// Assert
	if sidecar.RestartPolicy != "Always" {
		t.Errorf("restartPolicy = %q, want Always (native sidecar)", sidecar.RestartPolicy)
	}
	if sidecar.Image != "registry.example/minerva/registry-s3-credentials:v0.0.1" {
		t.Errorf("image = %q", sidecar.Image)
	}
	if sidecar.StartupProbe.Exec == nil || len(sidecar.StartupProbe.Exec.Command) < 2 || sidecar.StartupProbe.Exec.Command[1] != "probe" {
		t.Errorf("startupProbe = %+v, want an exec of `<binary> probe` (the kubelet cannot reach loopback)", sidecar.StartupProbe)
	}
	if sidecar.SecurityContext.AllowPrivilegeEscalation == nil || *sidecar.SecurityContext.AllowPrivilegeEscalation {
		t.Error("allowPrivilegeEscalation must be explicitly false")
	}
	if sidecar.SecurityContext.ReadOnlyRootFilesystem == nil || !*sidecar.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("readOnlyRootFilesystem must be true")
	}
	listen, _ := envByName(sidecar, "REGISTRY_S3_CREDENTIALS_LISTEN_ADDR")
	if !strings.HasPrefix(listen.Value, "127.0.0.1:") {
		t.Errorf("REGISTRY_S3_CREDENTIALS_LISTEN_ADDR = %q, must stay on loopback", listen.Value)
	}
	for name, want := range map[string]string{
		"REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": "storage-admin.storage.svc:8102",
		"REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL":             "http://hydra-public.paas-iam.svc:4444/oauth2/token",
	} {
		if e, ok := envByName(sidecar, name); !ok || e.Value != want {
			t.Errorf("%s = %q (set=%v), want %q", name, e.Value, ok, want)
		}
	}
}

func TestHydraClientReachesTheSidecarOnlyThroughSecretRefs(t *testing.T) {
	// Arrange
	sidecar := find(t, render(t, setsWith(nil)), "Deployment").Spec.Template.Spec.InitContainers[0]

	// Act / Assert
	for name, key := range map[string]string{
		"REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_ID":     "client-id",
		"REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_SECRET": "client-secret",
	} {
		e, ok := envByName(sidecar, name)
		if !ok || e.Value != "" || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
			t.Errorf("%s must come from a secretKeyRef", name)
			continue
		}
		if e.ValueFrom.SecretKeyRef.Name != "registry-hydra-client" || e.ValueFrom.SecretKeyRef.Key != key {
			t.Errorf("%s secretKeyRef = %+v, want registry-hydra-client/%s", name, e.ValueFrom.SecretKeyRef, key)
		}
	}
}

func TestMountsTheTokenCertificateFromTheConfiguredSecret(t *testing.T) {
	// Arrange
	sets := setsWith(map[string]string{"tokenCertSecretRef.name": "my-cert"})

	// Act
	pod := find(t, render(t, sets), "Deployment").Spec.Template.Spec

	// Assert
	for _, v := range pod.Volumes {
		if v.Secret != nil && v.Secret.SecretName == "my-cert" {
			return
		}
	}
	t.Errorf("no volume from Secret my-cert: %+v", pod.Volumes)
}

func TestRunsOneReplicaWithoutKubernetesAPIToken(t *testing.T) {
	// Arrange
	d := find(t, render(t, setsWith(nil)), "Deployment")

	// Act / Assert
	if d.Spec.Replicas != 1 {
		t.Errorf("replicas = %d, want 1 (the emptyDir cache is per Pod and zot GC is single-writer)", d.Spec.Replicas)
	}
	if a := d.Spec.Template.Spec.AutomountServiceAccountToken; a == nil || *a {
		t.Error("automountServiceAccountToken must be false")
	}
}

func TestServiceExposesZotOnTheTraefikRoutePort(t *testing.T) {
	// Arrange
	objs := render(t, setsWith(nil))

	// Act
	svc := find(t, objs, "Service")

	// Assert
	// deploy/helm/traefik/dynamic/registry-ingress-routers.yml targets zot.registry.svc.cluster.local:5000.
	if svc.Metadata.Name != "zot" || len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 5000 {
		t.Errorf("service = %s %+v, want zot on 5000", svc.Metadata.Name, svc.Spec.Ports)
	}
}

func TestNetworkPolicyAdmitsTenantBuildPodsOnly(t *testing.T) {
	// Arrange: Build Pods in the tenants' Environment namespaces push to zot
	sets := setsWith(map[string]string{
		"networkPolicy.allowedNamespaces[0]": "traefik",
		"networkPolicy.admitTenantBuildPods": "true",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert: a peer pairing a tenant namespace with a Build Pod, not every tenant Pod
	found := false
	for _, r := range np.Spec.Ingress {
		for _, f := range r.From {
			ns, pod := f.NamespaceSelector.MatchExpressions, f.PodSelector.MatchExpressions
			if len(ns) == 1 && ns[0].Key == "paas.dev/project-id" && ns[0].Operator == "Exists" &&
				len(pod) == 1 && pod[0].Key == "paas.dev/build-id" && pod[0].Operator == "Exists" {
				found = true
			}
		}
	}
	if !found {
		t.Error("no peer admits Pods labelled paas.dev/build-id in namespaces labelled paas.dev/project-id")
	}
}

func TestNetworkPolicyIsOffByDefaultAndAdmitsTheListedNamespaces(t *testing.T) {
	// Arrange / Act
	off := render(t, setsWith(nil))
	on := render(t, setsWith(map[string]string{
		"networkPolicy.allowedNamespaces[0]": "traefik",
		"networkPolicy.allowedNamespaces[1]": "paas-system",
	}))

	// Assert
	if has(off, "NetworkPolicy") {
		t.Error("NetworkPolicy rendered by default")
	}
	np := find(t, on, "NetworkPolicy")
	var got []string
	for _, r := range np.Spec.Ingress {
		for _, f := range r.From {
			got = append(got, f.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
		}
	}
	if strings.Join(got, ",") != "traefik,paas-system" {
		t.Errorf("admitted namespaces = %v, want [traefik paas-system]", got)
	}
}

// zot's default HTTP read timeout drops concurrent uploads of large layers
// (8 x 64MiB all failed at about 60s; with 600s all succeeded), so the chart
// sets it explicitly and lets a release override it.
func TestConfigExtendsTheHTTPReadTimeoutForLargeLayerUploads(t *testing.T) {
	cfg := zotConfig(t, setsWith(nil))
	if got := object(t, cfg, "http")["readTimeout"]; got != "600s" {
		t.Fatalf("http.readTimeout = %v, want 600s", got)
	}

	cfg = zotConfig(t, setsWith(map[string]string{"http.readTimeout": "15m"}))
	if got := object(t, cfg, "http")["readTimeout"]; got != "15m" {
		t.Fatalf("overridden http.readTimeout = %v, want 15m", got)
	}
}

// zot also has a default write timeout of about 60s. A large-layer upload that
// runs past it is stored (zot logs 201) but the response is never delivered, so
// the client sees a dropped connection (8 x 64MiB: 70-100s runs all returned
// curl status 000 without it, and all 201 at 64-75s with 600s).
func TestConfigExtendsTheHTTPWriteTimeoutForLargeLayerUploads(t *testing.T) {
	cfg := zotConfig(t, setsWith(nil))
	if got := object(t, cfg, "http")["writeTimeout"]; got != "600s" {
		t.Fatalf("http.writeTimeout = %v, want 600s", got)
	}

	cfg = zotConfig(t, setsWith(map[string]string{"http.writeTimeout": "15m"}))
	if got := object(t, cfg, "http")["writeTimeout"]; got != "15m" {
		t.Fatalf("overridden http.writeTimeout = %v, want 15m", got)
	}
}

const testHashKey = "0123456789abcdef"

func clusterSets(replicas string) map[string]string {
	return setsWith(map[string]string{"replicas": replicas, "cluster.hashKey": testHashKey})
}

func TestSingleReplicaRendersNoClusterConfigNoHeadlessServiceAndStaysADeployment(t *testing.T) {
	objs := render(t, setsWith(nil))

	if !has(objs, "Deployment") || has(objs, "StatefulSet") {
		t.Fatal("one replica must stay a Deployment (dev scripts roll out deploy/zot)")
	}
	for _, o := range objs {
		if o.Kind == "Service" && o.Spec.ClusterIP == "None" {
			t.Fatal("no headless Service is needed with one replica")
		}
	}
	if _, ok := zotConfig(t, setsWith(nil))["cluster"]; ok {
		t.Fatal("a single replica must not render a cluster block")
	}
}

// zot shards repositories across instances by a SipHash of the repository
// path over cluster.members, so the member list must be identical and stable
// on every instance: that needs per-Pod DNS names, hence a StatefulSet.
func TestMultipleReplicasRunAsAStatefulSetWithStableMemberNames(t *testing.T) {
	objs := render(t, clusterSets("3"))

	if has(objs, "Deployment") {
		t.Fatal("more than one replica needs stable Pod names, not a Deployment")
	}
	ss := find(t, objs, "StatefulSet")
	if ss.Spec.Replicas != 3 {
		t.Errorf("replicas = %d, want 3", ss.Spec.Replicas)
	}
	if ss.Spec.ServiceName != "zot-headless" {
		t.Errorf("serviceName = %q, want zot-headless", ss.Spec.ServiceName)
	}
	cluster := object(t, zotConfig(t, clusterSets("3")), "cluster")
	if cluster["hashKey"] != testHashKey {
		t.Errorf("hashKey = %v, want %s", cluster["hashKey"], testHashKey)
	}
	want := []any{
		"zot-0.zot-headless.registry.svc.cluster.local:5000",
		"zot-1.zot-headless.registry.svc.cluster.local:5000",
		"zot-2.zot-headless.registry.svc.cluster.local:5000",
	}
	got, _ := cluster["members"].([]any)
	if len(got) != len(want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("members[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestMultipleReplicasKeepDedupeAndTheSharedCacheOff(t *testing.T) {
	storage := object(t, zotConfig(t, clusterSets("2")), "storage")

	if storage["dedupe"] != false {
		t.Errorf("dedupe = %v, want false (scale-out needs no Valkey only without dedupe)", storage["dedupe"])
	}
	for _, key := range []string{"cacheDriver", "remoteCache"} {
		if _, ok := storage[key]; ok {
			t.Errorf("storage.%s must stay unset: it makes zot depend on Valkey at startup", key)
		}
	}
}

func TestMultipleReplicasRenderAHeadlessServiceThatPublishesNotReadyPods(t *testing.T) {
	var headless *k8sObject
	for _, o := range render(t, clusterSets("2")) {
		if o.Kind == "Service" && o.Metadata.Name == "zot-headless" {
			o := o
			headless = &o
		}
	}

	if headless == nil {
		t.Fatal("no zot-headless Service")
	}
	if headless.Spec.ClusterIP != "None" {
		t.Errorf("clusterIP = %q, want None", headless.Spec.ClusterIP)
	}
	// A starting member resolves its peers' names before they are ready, so
	// the records must exist for NotReady Pods too.
	if !headless.Spec.PublishNotReadyAddresses {
		t.Error("publishNotReadyAddresses must be true")
	}
}

func TestMultipleReplicasRequireAnExactlySixteenByteHashKey(t *testing.T) {
	for name, key := range map[string]string{"missing": "", "short": "tooshort", "long": "0123456789abcdefX"} {
		t.Run(name, func(t *testing.T) {
			sets := setsWith(map[string]string{"replicas": "2"})
			if key != "" {
				sets["cluster.hashKey"] = key
			}
			if out, err := helmTemplate(sets); err == nil {
				t.Fatalf("expected helm template to fail, got:\n%s", out)
			}
		})
	}
}

func TestMultipleReplicasLetMembersReachEachOtherThroughTheNetworkPolicy(t *testing.T) {
	sets := clusterSets("2")
	sets["networkPolicy.allowedNamespaces[0]"] = "traefik"
	np := find(t, render(t, sets), "NetworkPolicy")

	found := false
	for _, rule := range np.Spec.Ingress {
		for _, peer := range rule.From {
			if peer.PodSelector.MatchLabels["app.kubernetes.io/name"] == "zot" && len(peer.NamespaceSelector.MatchLabels) == 0 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("a member proxies a request to the instance that owns the repository, so zot Pods must be admitted by their own policy")
	}
}
