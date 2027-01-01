// Package seaweedfschart holds the Helm chart for the Storage Service's
// SeaweedFS backend (ADR-0061) and a test that guards the settings its
// tenant isolation depends on.
package seaweedfschart

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const consoleOrigin = "https://console.example"

var requiredSets = map[string]string{
	"allowedOrigin": consoleOrigin,
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Ingress  []struct {
			From []struct {
				NamespaceSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
				PodSelector struct {
					MatchLabels      map[string]string `yaml:"matchLabels"`
					MatchExpressions []struct {
						Key      string   `yaml:"key"`
						Operator string   `yaml:"operator"`
						Values   []string `yaml:"values"`
					} `yaml:"matchExpressions"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		Template struct {
			Metadata struct {
				Labels      map[string]string `yaml:"labels"`
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
					RunAsUser    int   `yaml:"runAsUser"`
				} `yaml:"securityContext"`
				Containers []struct {
					Name string   `yaml:"name"`
					Args []string `yaml:"args"`
				} `yaml:"containers"`
				Volumes []struct {
					Secret *struct {
						SecretName string `yaml:"secretName"`
					} `yaml:"secret"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "seaweedfs", ".", "--namespace", "paas-storage"}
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

func baseSets() map[string]string {
	out := make(map[string]string, len(requiredSets))
	for k, v := range requiredSets {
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

func find(t *testing.T, objs []k8sObject, kind, name string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("no %s %s rendered", kind, name)
	return k8sObject{}
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRefusesAWildcardCORSOrigin(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["allowedOrigin"] = "*"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered with a wildcard origin; SeaweedFS would let any site call S3:\n%s", out)
	}
}

func TestFilerRestrictsCORSToTheConsoleOrigin(t *testing.T) {
	// Arrange / Act
	filer := find(t, render(t, baseSets()), "StatefulSet", "seaweedfs-filer")

	// Assert
	args := filer.Spec.Template.Spec.Containers[0].Args
	if !slices.Contains(args, "-s3.allowedOrigins="+consoleOrigin) {
		t.Errorf("filer args %v do not restrict -s3.allowedOrigins to %s", args, consoleOrigin)
	}
}

func TestFilerReadsTheS3ConfigFromTheExistingSecret(t *testing.T) {
	// Arrange / Act
	filer := find(t, render(t, baseSets()), "StatefulSet", "seaweedfs-filer")

	// Assert
	vols := filer.Spec.Template.Spec.Volumes
	if len(vols) != 1 || vols[0].Secret == nil || vols[0].Secret.SecretName != "seaweedfs-s3" {
		t.Errorf("volumes = %+v, want the seaweedfs-s3 Secret", vols)
	}
}

func TestEveryComponentRunsAsNonRootUID1000(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())

	for _, name := range []string{"seaweedfs-master", "seaweedfs-volume", "seaweedfs-filer"} {
		t.Run(name, func(t *testing.T) {
			// Act
			sc := find(t, objs, "StatefulSet", name).Spec.Template.Spec.SecurityContext

			// Assert
			if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot || sc.RunAsUser != 1000 {
				t.Errorf("securityContext = %+v, want runAsNonRoot uid 1000 (the entrypoint's chown fails otherwise)", sc)
			}
		})
	}
}

func TestNetworkPolicyLetsTraefikReachOnlyTheS3Port(t *testing.T) {
	// Arrange / Act
	np := find(t, render(t, baseSets()), "NetworkPolicy", "seaweedfs-internal")

	// Assert
	for _, rule := range np.Spec.Ingress {
		for _, from := range rule.From {
			if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "traefik" ||
				from.PodSelector.MatchLabels["app.kubernetes.io/name"] != "traefik" {
				continue
			}
			if len(rule.Ports) != 1 || rule.Ports[0].Port != 8333 {
				t.Fatalf("traefik ingress ports = %v, want only 8333 (never the filer or master)", rule.Ports)
			}
			return
		}
	}
	t.Fatal("no ingress rule admits the traefik pods; the public S3 ingress would be unreachable")
}

func TestNetworkPolicyLetsBuildControllerAndBuildAdminReachOnlyTheS3Port(t *testing.T) {
	// Arrange / Act
	np := find(t, render(t, baseSets()), "NetworkPolicy", "seaweedfs-internal")

	// Assert: build-controller archives the log, build-admin reads it back (IMP-32).
	for _, rule := range np.Spec.Ingress {
		for _, from := range rule.From {
			if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "build" {
				continue
			}
			var apps []string
			for _, e := range from.PodSelector.MatchExpressions {
				if e.Key == "app" && e.Operator == "In" {
					apps = e.Values
				}
			}
			if !slices.Contains(apps, "build-controller") || !slices.Contains(apps, "build-admin") {
				continue
			}
			if len(rule.Ports) != 1 || rule.Ports[0].Port != 8333 {
				t.Fatalf("build ingress ports = %v, want only 8333", rule.Ports)
			}
			return
		}
	}
	t.Fatal("no ingress rule admits both build-controller and build-admin; archiving or reading Build logs times out")
}

func TestNetworkPolicyLetsThePlatformPostgresReachOnlyTheS3Port(t *testing.T) {
	// Arrange / Act
	np := find(t, render(t, baseSets()), "NetworkPolicy", "seaweedfs-internal")

	// Assert
	for _, rule := range np.Spec.Ingress {
		for _, from := range rule.From {
			if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "postgres" ||
				from.PodSelector.MatchLabels["cnpg.io/cluster"] != "postgres" {
				continue
			}
			if len(rule.Ports) != 1 || rule.Ports[0].Port != 8333 {
				t.Fatalf("postgres ingress ports = %v, want only 8333", rule.Ports)
			}
			return
		}
	}
	t.Fatal("no ingress rule admits the platform Postgres pods; WAL archiving to postgres-backups would hang")
}

const masterHost = "seaweedfs-master-%d.seaweedfs-master.paas-storage.svc:9333"

func argValue(args []string, prefix string) string {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return strings.TrimPrefix(a, prefix)
		}
	}
	return ""
}

func masterList(n int) string {
	hosts := make([]string, n)
	for i := range hosts {
		hosts[i] = strings.Replace(masterHost, "%d", string(rune('0'+i)), 1)
	}
	return strings.Join(hosts, ",")
}

func redundantSets() map[string]string {
	sets := baseSets()
	sets["master.replicas"] = "3"
	sets["volume.replicas"] = "2"
	sets["defaultReplication"] = "001"
	return sets
}

func TestDefaultsKeepTheSmallestTopologyWithoutReplication(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	master := find(t, objs, "StatefulSet", "seaweedfs-master")
	volume := find(t, objs, "StatefulSet", "seaweedfs-volume")
	filer := find(t, objs, "StatefulSet", "seaweedfs-filer")

	// Assert
	if master.Spec.Replicas != 1 || volume.Spec.Replicas != 1 || filer.Spec.Replicas != 1 {
		t.Errorf("replicas = master %d, volume %d, filer %d, want 1 each (ADR-0060)",
			master.Spec.Replicas, volume.Spec.Replicas, filer.Spec.Replicas)
	}
	margs := master.Spec.Template.Spec.Containers[0].Args
	if argValue(margs, "-peers=") != "" || argValue(margs, "-defaultReplication=") != "000" {
		t.Errorf("master args = %v, want no -peers and -defaultReplication=000", margs)
	}
	if got := argValue(volume.Spec.Template.Spec.Containers[0].Args, "-mserver="); got != masterList(1) {
		t.Errorf("volume -mserver = %q, want %q", got, masterList(1))
	}
	if got := argValue(filer.Spec.Template.Spec.Containers[0].Args, "-master="); got != masterList(1) {
		t.Errorf("filer -master = %q, want %q", got, masterList(1))
	}
}

func TestRedundantTopologyPeersTheMastersAndPointsEveryClientAtAllOfThem(t *testing.T) {
	// Arrange / Act
	objs := render(t, redundantSets())
	master := find(t, objs, "StatefulSet", "seaweedfs-master")
	volume := find(t, objs, "StatefulSet", "seaweedfs-volume")
	filer := find(t, objs, "StatefulSet", "seaweedfs-filer")

	// Assert
	if master.Spec.Replicas != 3 || volume.Spec.Replicas != 2 {
		t.Errorf("replicas = master %d, volume %d, want 3 and 2", master.Spec.Replicas, volume.Spec.Replicas)
	}
	margs := master.Spec.Template.Spec.Containers[0].Args
	if got := argValue(margs, "-peers="); got != masterList(3) {
		t.Errorf("master -peers = %q, want %q", got, masterList(3))
	}
	if got := argValue(margs, "-defaultReplication="); got != "001" {
		t.Errorf("master -defaultReplication = %q, want 001", got)
	}
	if got := argValue(volume.Spec.Template.Spec.Containers[0].Args, "-mserver="); got != masterList(3) {
		t.Errorf("volume -mserver = %q, want all three masters", got)
	}
	if got := argValue(filer.Spec.Template.Spec.Containers[0].Args, "-master="); got != masterList(3) {
		t.Errorf("filer -master = %q, want all three masters", got)
	}
	if filer.Spec.Replicas != 1 {
		t.Errorf("filer replicas = %d, want 1: its metadata is a local store, not shared", filer.Spec.Replicas)
	}
}

func TestRefusesATopologyThatCannotWork(t *testing.T) {
	cases := map[string]map[string]string{
		"an even number of masters cannot elect a leader reliably": {"master.replicas": "2"},
		"replication 001 needs two volume servers":                 {"defaultReplication": "001"},
		"a malformed replication code":                             {"defaultReplication": "1"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			for k, v := range extra {
				sets[k] = v
			}

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered: %s", name)
			}
			if !strings.Contains(out, "must") {
				t.Errorf("error does not say what to change: %s", out)
			}
		})
	}
}

func gatewaySets() map[string]string {
	sets := baseSets()
	sets["s3Gateway.enabled"] = "true"
	return sets
}

func TestStandaloneGatewayTakesS3OffTheFilerAndRepointsTheService(t *testing.T) {
	// Arrange / Act
	out, err := helmTemplate(gatewaySets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	objs := render(t, gatewaySets())
	filer := find(t, objs, "StatefulSet", "seaweedfs-filer")
	gw := find(t, objs, "Deployment", "seaweedfs-s3-gateway")

	// Assert
	for _, a := range filer.Spec.Template.Spec.Containers[0].Args {
		if strings.HasPrefix(a, "-s3") {
			t.Errorf("filer still serves S3 (%s) next to the standalone gateway", a)
		}
	}
	gargs := gw.Spec.Template.Spec.Containers[0].Args
	if gargs[0] != "s3" || !slices.Contains(gargs, "-allowedOrigins="+consoleOrigin) {
		t.Errorf("gateway args %v: want `s3` with the console origin restriction", gargs)
	}
	if got := argValue(gargs, "-filer="); got != "seaweedfs-filer-0.seaweedfs-filer.paas-storage.svc:8888" {
		t.Errorf("gateway -filer = %q", got)
	}
	if !strings.Contains(out, "app.kubernetes.io/name: seaweedfs-s3-gateway\n  ports:") {
		t.Errorf("seaweedfs-s3 Service does not select the gateway Pods:\n%s", out)
	}
}

func TestStandaloneGatewayIsOffByDefault(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	for _, o := range objs {
		if o.Kind == "Deployment" {
			t.Errorf("Deployment %s rendered with defaults", o.Metadata.Name)
		}
	}
}

func TestStandaloneGatewayAutoscalingDropsFixedReplicasAndAddsHPAAndPDB(t *testing.T) {
	// Arrange
	sets := gatewaySets()
	sets["s3Gateway.autoscaling.enabled"] = "true"

	// Act
	objs := render(t, sets)

	// Assert
	find(t, objs, "HorizontalPodAutoscaler", "seaweedfs-s3-gateway")
	find(t, objs, "PodDisruptionBudget", "seaweedfs-s3-gateway")
	if r := find(t, objs, "Deployment", "seaweedfs-s3-gateway").Spec.Replicas; r != 0 {
		t.Errorf("replicas = %d, want unset so the HPA owns it", r)
	}
}

func postgresStoreSets() map[string]string {
	sets := baseSets()
	sets["filer.metadataStore.type"] = "postgres"
	sets["filer.metadataStore.postgres.host"] = "seaweedfs-db-rw.seaweedfs-db.svc"
	sets["filer.metadataStore.postgres.passwordSecretName"] = "seaweedfs-filer-db"
	return sets
}

func TestFilerUsesLocalLeveldbByDefault(t *testing.T) {
	// Arrange / Act
	out, err := helmTemplate(baseSets())

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(out, "filer.toml") || strings.Contains(out, "WEED_POSTGRES2") {
		t.Errorf("default render configures an external metadata store:\n%s", out)
	}
}

func TestPostgresMetadataStoreMountsFilerTomlAndReadsThePasswordFromTheSecret(t *testing.T) {
	// Arrange / Act
	out, err := helmTemplate(postgresStoreSets())

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		"enabled = false",
		`name      VARCHAR(65535) COLLATE "C"`,
		"name: WEED_POSTGRES2_PASSWORD",
		`name: "seaweedfs-filer-db"`,
		"path: filer.toml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "password =") {
		t.Errorf("password written into the ConfigMap:\n%s", out)
	}
	// A file subPath mount cannot be created on the read-only root filesystem (kind: "not a directory").
	if strings.Contains(out, "subPath") {
		t.Errorf("filer.toml must not be a subPath mount:\n%s", out)
	}
}

// The filer cannot bound a query to a Postgres whose node died: it hung every bucket operation for as
// long as the kernel kept retrying. The proxy beside it closes such a connection.
func TestFilerReachesPostgresThroughAProxyThatDropsADeadPrimary(t *testing.T) {
	// Arrange / Act
	out, err := helmTemplate(postgresStoreSets())

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		`hostname = "127.0.0.1"`,
		"bind 127.0.0.1:5432",
		// HAProxy's own resolver ignores the search list, so the Service's full name.
		"do-resolve(txn.primary,cluster,ipv4) str(seaweedfs-db-rw.seaweedfs-db.svc.cluster.local)",
		// HAProxy ignores tcp-ut, without a word, on a server given by name.
		"server primary 0.0.0.0:5432 tcp-ut 35s",
		"tcp-request inspect-delay 5s",
		"reject unless { var(txn.primary) -m found }",
		"option srvtcpka",
		// The filer must not start first: it exits when it cannot reach its store.
		"restartPolicy: Always",
		"startupProbe:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
}

func TestMetadataProxyKeepsAHostOutsideTheClusterAsItIs(t *testing.T) {
	// Arrange
	sets := postgresStoreSets()
	sets["filer.metadataStore.postgres.host"] = "db.example.com"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if !strings.Contains(out, "str(db.example.com)") {
		t.Errorf("host changed:\n%s", out)
	}
}

// The proxy would refuse every connection: an address has no DNS answer.
func TestRefusesAPostgresHostGivenAsAnAddress(t *testing.T) {
	for _, host := range []string{"10.0.0.5", "fd00::5"} {
		sets := postgresStoreSets()
		sets["filer.metadataStore.postgres.host"] = host
		if out, err := helmTemplate(sets); err == nil || !strings.Contains(out, "must be a DNS name") {
			t.Errorf("rendered with host %s: err=%v", host, err)
		}
	}
}

func TestLocalMetadataStoreRunsNoProxy(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(out, "haproxy") {
		t.Errorf("a proxy without a Postgres store:\n%s", out)
	}
}

func TestPostgresMetadataStoreKeepsTheS3ConfigWhenTheFilerServesS3(t *testing.T) {
	// Arrange / Act
	out, err := helmTemplate(postgresStoreSets())

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	// One projected volume carries both, because /etc/seaweedfs is a single mount.
	for _, want := range []string{"name: filer-config", "projected:", "path: s3.json", "path: iam.json", "path: filer.toml"} {
		if !strings.Contains(out, want) {
			t.Errorf("filer config volume lacks %q:\n%s", want, out)
		}
	}
}

// Without the rule SeaweedFS acknowledges a write that a power loss then drops.
func TestBucketWritesAreSyncedBeforeTheyAreAcknowledged(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"name: seaweedfs-sync-writes", "post-install,post-upgrade", "fs.configure -locationPrefix=/buckets/ -fsync -apply"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the rendered chart", want)
		}
	}
}

func TestPostgresMetadataStoreRequiresHostAndPasswordSecret(t *testing.T) {
	for _, key := range []string{
		"filer.metadataStore.postgres.host",
		"filer.metadataStore.postgres.passwordSecretName",
	} {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := postgresStoreSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil || !strings.Contains(out, "required") {
				t.Fatalf("rendered without %s: %v\n%s", key, err, out)
			}
		})
	}
}

func multiFilerSets() map[string]string {
	sets := postgresStoreSets()
	sets["s3Gateway.enabled"] = "true"
	sets["filer.replicas"] = "3"
	return sets
}

func TestFilerRunsOneReplicaByDefault(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	if r := find(t, objs, "StatefulSet", "seaweedfs-filer").Spec.Replicas; r != 1 {
		t.Errorf("filer replicas = %d, want 1", r)
	}
}

func TestSeveralFilersShareThePostgresStoreAndTheGatewayListsAllOfThem(t *testing.T) {
	// Arrange / Act
	objs := render(t, multiFilerSets())

	// Assert
	if r := find(t, objs, "StatefulSet", "seaweedfs-filer").Spec.Replicas; r != 3 {
		t.Errorf("filer replicas = %d, want 3", r)
	}
	gw := find(t, objs, "Deployment", "seaweedfs-s3-gateway")
	got := argValue(gw.Spec.Template.Spec.Containers[0].Args, "-filer=")
	want := "seaweedfs-filer-0.seaweedfs-filer.paas-storage.svc:8888," +
		"seaweedfs-filer-1.seaweedfs-filer.paas-storage.svc:8888," +
		"seaweedfs-filer-2.seaweedfs-filer.paas-storage.svc:8888"
	if got != want {
		t.Errorf("gateway -filer = %q, want %q", got, want)
	}
}

func TestRefusesSeveralFilersWithoutASharedStoreOrAStandaloneGateway(t *testing.T) {
	cases := map[string]func(map[string]string){
		"a local leveldb is private to one filer": func(s map[string]string) {
			delete(s, "filer.metadataStore.type")
		},
		"the in-process gateway cannot front several filers": func(s map[string]string) {
			delete(s, "s3Gateway.enabled")
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			sets := multiFilerSets()
			mutate(sets)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered: %s", name)
			}
			if !strings.Contains(out, "must") {
				t.Errorf("error does not say what to change: %s", out)
			}
		})
	}
}

func TestPostgresPoolSizeIsConfigurablePerFiler(t *testing.T) {
	cases := map[string]struct {
		set  string
		want string
	}{
		"default":  {"", "connection_max_open = 100"},
		"override": {"30", "connection_max_open = 30"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			sets := postgresStoreSets()
			if tc.set != "" {
				sets["filer.metadataStore.postgres.maxConnections"] = tc.set
			}

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			if !strings.Contains(out, tc.want) || !strings.Contains(out, strings.Replace(tc.want, "open", "idle", 1)) {
				t.Errorf("want %q (and the idle pool equal to it) in:\n%s", tc.want, out)
			}
		})
	}
}

func TestRefusesAPostgresPoolSizeBelowOne(t *testing.T) {
	// Arrange
	sets := postgresStoreSets()
	sets["filer.metadataStore.postgres.maxConnections"] = "0"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil || !strings.Contains(out, "must") {
		t.Fatalf("rendered a zero pool: err=%v\n%s", err, out)
	}
}

func TestRefusesAnUnknownMetadataStore(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["filer.metadataStore.type"] = "mysql"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered with an unknown store:\n%s", out)
	}
}

func TestVolumeServerExposesDiskMetricsToPrometheus(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	vol := find(t, objs, "StatefulSet", "seaweedfs-volume")
	np := find(t, objs, "NetworkPolicy", "seaweedfs-internal")

	// Assert: the volume server serves /metrics and opts in to the annotated-pods scrape job.
	if !slices.Contains(vol.Spec.Template.Spec.Containers[0].Args, "-metricsPort=9327") {
		t.Errorf("volume args = %v, want -metricsPort=9327", vol.Spec.Template.Spec.Containers[0].Args)
	}
	ann := vol.Spec.Template.Metadata.Annotations
	if ann["paas.dev/scrape"] != "true" || ann["paas.dev/scrape-port"] != "9327" {
		t.Errorf("annotations = %v, want paas.dev/scrape=true and scrape-port=9327", ann)
	}
	// Assert: Prometheus may reach only the metrics port.
	for _, rule := range np.Spec.Ingress {
		for _, from := range rule.From {
			if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "monitoring" {
				continue
			}
			if len(rule.Ports) != 1 || rule.Ports[0].Port != 9327 {
				t.Fatalf("prometheus ingress ports = %v, want only 9327", rule.Ports)
			}
			return
		}
	}
	t.Fatal("no ingress rule admits the monitoring namespace on the metrics port")
}

// The master alone knows which volumes lack a copy (SeaweedFSVolumesUnderReplicated).
func TestMasterExposesReplicaMetricsToPrometheus(t *testing.T) {
	// Arrange / Act
	m := find(t, render(t, baseSets()), "StatefulSet", "seaweedfs-master").Spec.Template

	// Assert
	if !slices.Contains(m.Spec.Containers[0].Args, "-metricsPort=9327") {
		t.Errorf("master args = %v, want -metricsPort=9327", m.Spec.Containers[0].Args)
	}
	if a := m.Metadata.Annotations; a["paas.dev/scrape"] != "true" || a["paas.dev/scrape-port"] != "9327" {
		t.Errorf("annotations = %v, want paas.dev/scrape=true and scrape-port=9327", a)
	}
	// The annotated-pods job takes the job label from it.
	if got := m.Metadata.Labels["app"]; got != "seaweedfs-master" {
		t.Errorf("app label = %q, want seaweedfs-master", got)
	}
}

// With different ports, Prometheus must reach both.
func TestPrometheusReachesTheMasterAndVolumeMetricsPorts(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["master.metricsPort"] = "9328"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy", "seaweedfs-internal")

	// Assert
	for _, rule := range np.Spec.Ingress {
		if len(rule.From) == 1 && rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == "monitoring" {
			if len(rule.Ports) != 2 || rule.Ports[0].Port != 9327 || rule.Ports[1].Port != 9328 {
				t.Fatalf("prometheus ingress ports = %v, want 9327 and 9328", rule.Ports)
			}
			return
		}
	}
	t.Fatal("no ingress rule admits the monitoring namespace")
}

func TestStandaloneStorageClusterAdmitsOnlyTraefikAndItsOwnPods(t *testing.T) {
	// Arrange: a Storage cluster that holds nothing but SeaweedFS (storage-cluster-separation D1: Traefik is the entrance)
	sets := baseSets()
	sets["networkPolicy.platformClients"] = "false"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy", "seaweedfs-internal")

	// Assert: the Platform namespaces do not exist in this cluster, so no rule may name them
	var traefikRules int
	for _, rule := range np.Spec.Ingress {
		for _, from := range rule.From {
			ns := from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]
			switch ns {
			case "":
				continue
			case "traefik":
				traefikRules++
				if len(rule.Ports) != 1 || rule.Ports[0].Port != 8333 {
					t.Fatalf("traefik ingress ports = %v, want only 8333", rule.Ports)
				}
			case "monitoring":
			default:
				t.Errorf("standalone Storage cluster admits namespace %q; only traefik (and monitoring) are allowed", ns)
			}
		}
	}
	if traefikRules != 1 {
		t.Fatalf("traefik rules = %d, want 1", traefikRules)
	}
}

func TestPlatformClientsRulesAreOnByDefault(t *testing.T) {
	// Arrange / Act
	np := find(t, render(t, baseSets()), "NetworkPolicy", "seaweedfs-internal")

	// Assert
	var namespaces []string
	for _, rule := range np.Spec.Ingress {
		for _, from := range rule.From {
			namespaces = append(namespaces, from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
		}
	}
	for _, want := range []string{"storage", "registry", "build", "postgres"} {
		if !slices.Contains(namespaces, want) {
			t.Errorf("default policy does not admit namespace %q", want)
		}
	}
}
