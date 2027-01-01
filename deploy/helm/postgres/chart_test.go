// Package postgreschart holds the Helm chart for the platform Postgres (a
// CloudNativePG Cluster with one owner role and database per service) and a
// test that guards per-service isolation and that no password is in the chart.
package postgreschart

import (
	"bytes"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"imageName":                "ghcr.io/cloudnative-pg/postgresql:18-standard-trixie",
	"storage.size":             "100Gi",
	"storage.storageClassName": "fast",
}

type k8sObject struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Name      string `yaml:"name"`
		Owner     string `yaml:"owner"`
		Instances int    `yaml:"instances"`
		Affinity  struct {
			Enabled     bool   `yaml:"enablePodAntiAffinity"`
			TopologyKey string `yaml:"topologyKey"`
			Type        string `yaml:"podAntiAffinityType"`
		} `yaml:"affinity"`
		Postgresql struct {
			Parameters map[string]string `yaml:"parameters"`
		} `yaml:"postgresql"`
		Schedule  string `yaml:"schedule"`
		Method    string `yaml:"method"`
		Immediate bool   `yaml:"immediate"`
		Plugins   []struct {
			Name          string            `yaml:"name"`
			IsWALArchiver bool              `yaml:"isWALArchiver"`
			Parameters    map[string]string `yaml:"parameters"`
		} `yaml:"plugins"`
		RetentionPolicy string `yaml:"retentionPolicy"`
		Bootstrap       struct {
			Recovery struct {
				Source         string `yaml:"source"`
				RecoveryTarget struct {
					TargetTime string `yaml:"targetTime"`
				} `yaml:"recoveryTarget"`
			} `yaml:"recovery"`
		} `yaml:"bootstrap"`
		ExternalClusters []struct {
			Name   string `yaml:"name"`
			Plugin struct {
				Name       string            `yaml:"name"`
				Parameters map[string]string `yaml:"parameters"`
			} `yaml:"plugin"`
		} `yaml:"externalClusters"`
		Configuration struct {
			DestinationPath string `yaml:"destinationPath"`
			EndpointURL     string `yaml:"endpointURL"`
			S3Credentials   map[string]struct {
				Name string `yaml:"name"`
				Key  string `yaml:"key"`
			} `yaml:"s3Credentials"`
		} `yaml:"configuration"`
		Cluster struct {
			Name string `yaml:"name"`
		} `yaml:"cluster"`
		Managed struct {
			Roles []struct {
				Name           string `yaml:"name"`
				Login          bool   `yaml:"login"`
				Superuser      bool   `yaml:"superuser"`
				CreateRole     bool   `yaml:"createrole"`
				PasswordSecret struct {
					Name string `yaml:"name"`
				} `yaml:"passwordSecret"`
			} `yaml:"roles"`
		} `yaml:"managed"`
		Ingress []struct {
			From []struct {
				PodSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"podSelector"`
				NamespaceSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		PodSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
		Type      string `yaml:"type"`
		PgBouncer struct {
			PoolMode   string            `yaml:"poolMode"`
			Parameters map[string]string `yaml:"parameters"`
		} `yaml:"pgbouncer"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "postgres", ".", "--namespace", "postgres"}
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

func ofKind(objs []k8sObject, kind string) []k8sObject {
	var out []k8sObject
	for _, o := range objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out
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

func TestRunsAPrimaryAndTwoReplicasByDefault(t *testing.T) {
	// Arrange / Act
	cluster := ofKind(render(t, baseSets()), "Cluster")[0]

	// Assert
	if cluster.Spec.Instances != 3 {
		t.Errorf("instances = %d, want 3 for automatic failover", cluster.Spec.Instances)
	}
}

func TestInstancesAreKeptOnDifferentNodes(t *testing.T) {
	required := baseSets()
	required["podAntiAffinity"] = "required"
	for want, sets := range map[string]map[string]string{"preferred": baseSets(), "required": required} {
		a := ofKind(render(t, sets), "Cluster")[0].Spec.Affinity
		if !a.Enabled || a.TopologyKey != "kubernetes.io/hostname" || a.Type != want {
			t.Errorf("affinity = %+v, want %s across nodes", a, want)
		}
	}

	unknown := baseSets()
	unknown["podAntiAffinity"] = "always"
	if out, err := helmTemplate(unknown); err == nil || !strings.Contains(out, "podAntiAffinity must be preferred or required") {
		t.Errorf("podAntiAffinity=always: err = %v, output %s", err, out)
	}
}

func TestEachServiceGetsItsOwnDatabaseOwnedByItsOwnRole(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	dbs := ofKind(objs, "Database")
	roles := ofKind(objs, "Cluster")[0].Spec.Managed.Roles

	// Assert
	want := []string{"iam", "project", "organization", "audit", "notification", "routing", "pubsub", "metering", "ai", "secret", "manifest", "hydra"}
	if len(dbs) != len(want) || len(roles) != len(want) {
		t.Fatalf("got %d databases and %d roles, want %d each", len(dbs), len(roles), len(want))
	}
	for i, name := range want {
		if dbs[i].Spec.Name != name || dbs[i].Spec.Owner != name || dbs[i].Spec.Cluster.Name != "postgres" {
			t.Errorf("database %d = %+v, want %s owned by role %s in cluster postgres", i, dbs[i].Spec, name, name)
		}
		r := roles[i]
		if r.Name != name || !r.Login || r.Superuser {
			t.Errorf("role %d = %+v, want a non-superuser login role %s", i, r, name)
		}
		if r.PasswordSecret.Name != "postgres-"+name {
			t.Errorf("role %s password Secret = %q, want postgres-%s", name, r.PasswordSecret.Name, name)
		}
	}
}

func TestClientPortIsClosedUntilClientsAreListed(t *testing.T) {
	// Arrange / Act
	noPooler := baseSets()
	noPooler["pooler.enabled"] = "false"
	noPooler["networkPolicy.prometheusNamespace"] = ""
	closed := ofKind(render(t, noPooler), "NetworkPolicy")[0]
	sets := baseSets()
	sets["pooler.enabled"] = "false"
	sets["networkPolicy.prometheusNamespace"] = ""
	sets["networkPolicy.clientFrom[0].podSelector.matchLabels.app"] = "iam-admin"
	open := ofKind(render(t, sets), "NetworkPolicy")[0]

	// Assert
	if len(closed.Spec.Ingress) != 3 {
		t.Errorf("ingress = %+v, want only the instance, operator and grants Job rules without clientFrom", closed.Spec.Ingress)
	}
	if len(open.Spec.Ingress) != 4 || open.Spec.Ingress[2].Ports[0].Port != 5432 {
		t.Errorf("ingress = %+v, want a client rule on 5432", open.Spec.Ingress)
	}
}

func TestOnlyIAMMayCreateRoles(t *testing.T) {
	// Arrange / Act
	roles := ofKind(render(t, baseSets()), "Cluster")[0].Spec.Managed.Roles

	// Assert: IAM's migration creates the NOLOGIN iam_authz_readonly role, so
	// its owner needs CREATEROLE; no other service may create roles.
	for _, r := range roles {
		if want := r.Name == "iam"; r.CreateRole != want {
			t.Errorf("role %s createrole = %v, want %v", r.Name, r.CreateRole, want)
		}
	}
}

func backupSets() map[string]string {
	sets := baseSets()
	sets["backup.enabled"] = "true"
	sets["backup.endpointURL"] = "http://seaweedfs-s3.paas-storage.svc:8333"
	sets["backup.bucket"] = "postgres-backups"
	sets["backup.credentialsSecret"] = "postgres-backup-s3"
	return sets
}

func TestBackupIsOffByDefault(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	if got := len(ofKind(objs, "ObjectStore")) + len(ofKind(objs, "ScheduledBackup")); got != 0 {
		t.Errorf("rendered %d backup objects with backup.enabled unset", got)
	}
	if plugins := ofKind(objs, "Cluster")[0].Spec.Plugins; len(plugins) != 0 {
		t.Errorf("Cluster declares plugins %+v with backup.enabled unset", plugins)
	}
}

func TestBackupFailsWithoutEachRequiredValue(t *testing.T) {
	for _, key := range []string{"backup.endpointURL", "backup.bucket", "backup.credentialsSecret"} {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := backupSets()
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

func TestBackupArchivesWALAndTakesDailyBaseBackupsThroughOneObjectStore(t *testing.T) {
	// Arrange / Act
	objs := render(t, backupSets())
	stores := ofKind(objs, "ObjectStore")
	scheduled := ofKind(objs, "ScheduledBackup")
	cluster := ofKind(objs, "Cluster")[0]

	// Assert
	if len(stores) != 1 || len(scheduled) != 1 {
		t.Fatalf("got %d ObjectStores and %d ScheduledBackups, want one each", len(stores), len(scheduled))
	}
	if len(cluster.Spec.Plugins) != 1 {
		t.Fatalf("plugins = %+v, want the Barman Cloud plugin", cluster.Spec.Plugins)
	}
	plugin := cluster.Spec.Plugins[0]
	if plugin.Name != "barman-cloud.cloudnative-pg.io" || !plugin.IsWALArchiver {
		t.Errorf("plugin = %+v, want the Barman Cloud plugin as WAL archiver", plugin)
	}
	if plugin.Parameters["barmanObjectName"] != stores[0].Metadata.Name {
		t.Errorf("barmanObjectName = %q, want the ObjectStore %q", plugin.Parameters["barmanObjectName"], stores[0].Metadata.Name)
	}
	if s := scheduled[0].Spec; s.Method != "plugin" || s.Cluster.Name != "postgres" || !s.Immediate || s.Schedule == "" {
		t.Errorf("ScheduledBackup spec = %+v, want an immediate plugin backup of cluster postgres on a schedule", s)
	}
}

func TestBackupUsesAStaticKeyFromAnExistingSecretAndNoSessionToken(t *testing.T) {
	// Arrange / Act
	store := ofKind(render(t, backupSets()), "ObjectStore")[0].Spec

	// Assert: the key must not come from an STS exchange, which would need IAM and
	// Hydra, and both keep their state in this Postgres (a restore could not start).
	creds := store.Configuration.S3Credentials
	if creds["accessKeyId"].Name != "postgres-backup-s3" || creds["accessKeyId"].Key != "ACCESS_KEY_ID" {
		t.Errorf("accessKeyId = %+v, want key ACCESS_KEY_ID of Secret postgres-backup-s3", creds["accessKeyId"])
	}
	if creds["secretAccessKey"].Name != "postgres-backup-s3" || creds["secretAccessKey"].Key != "ACCESS_SECRET_KEY" {
		t.Errorf("secretAccessKey = %+v, want key ACCESS_SECRET_KEY of Secret postgres-backup-s3", creds["secretAccessKey"])
	}
	if _, ok := creds["sessionToken"]; ok {
		t.Error("ObjectStore reads a session token; the backup key must be static")
	}
	if store.Configuration.DestinationPath != "s3://postgres-backups/postgres" ||
		store.Configuration.EndpointURL != "http://seaweedfs-s3.paas-storage.svc:8333" {
		t.Errorf("configuration = %+v, want s3://postgres-backups/postgres on the given endpoint", store.Configuration)
	}
	if store.RetentionPolicy == "" {
		t.Error("retentionPolicy is empty; old backups would never expire")
	}
}

func poolerSets() map[string]string {
	sets := baseSets()
	sets["pooler.enabled"] = "true"
	sets["networkPolicy.clientFrom[0].podSelector.matchLabels.app"] = "iam-admin"
	return sets
}

func TestSessionPoolerIsOnByDefaultAndTransactionPoolerIsOptIn(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert: the session Pooler bounds server connections without a code change; the
	// transaction one needs a per-service decision, so it stays off.
	poolers := ofKind(objs, "Pooler")
	if len(poolers) != 1 || poolers[0].Metadata.Name != "postgres-pooler-rw" {
		t.Fatalf("poolers = %+v, want only postgres-pooler-rw by default", poolers)
	}
}

func TestPoolerCanBeTurnedOff(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["pooler.enabled"] = "false"

	// Act
	objs := render(t, sets)

	// Assert
	if got := len(ofKind(objs, "Pooler")); got != 0 {
		t.Errorf("rendered %d Poolers with pooler.enabled=false", got)
	}
}

func TestPoolerFrontsThePrimaryWithPgBouncerInSessionModeByDefault(t *testing.T) {
	// Arrange / Act
	poolers := ofKind(render(t, poolerSets()), "Pooler")

	// Assert: session mode keeps prepared statements and advisory locks working,
	// so a service can switch to the pooler without code changes.
	if len(poolers) != 1 {
		t.Fatalf("got %d Poolers, want 1", len(poolers))
	}
	p := poolers[0]
	if p.Metadata.Name != "postgres-pooler-rw" || p.Spec.Cluster.Name != "postgres" || p.Spec.Type != "rw" {
		t.Errorf("pooler = %+v, want rw pooler postgres-pooler-rw for cluster postgres", p)
	}
	if p.Spec.Instances != 2 {
		t.Errorf("instances = %d, want 2 so one can restart without dropping clients", p.Spec.Instances)
	}
	if p.Spec.PgBouncer.PoolMode != "session" {
		t.Errorf("poolMode = %q, want session", p.Spec.PgBouncer.PoolMode)
	}
	if p.Spec.PgBouncer.Parameters["max_client_conn"] == "" {
		t.Error("pgbouncer parameter max_client_conn is not set")
	}
	// A waiting session-mode client gets a connection only when another disconnects, so one
	// PgBouncer must fit iam's pools (iam-authz 10, iam-admin 5 per Pod) at 2 replicas plus surge.
	if size, err := strconv.Atoi(p.Spec.PgBouncer.Parameters["default_pool_size"]); err != nil || size < 3*(10+5) {
		t.Errorf("default_pool_size = %q, want at least %d", p.Spec.PgBouncer.Parameters["default_pool_size"], 3*(10+5))
	}
	// Without these a dead client or a dead Postgres is held on to for some 15 minutes.
	for k, want := range map[string]string{"tcp_keepalive": "1", "tcp_keepidle": "20", "tcp_keepintvl": "5", "tcp_keepcnt": "3", "tcp_user_timeout": "35000"} {
		if got := p.Spec.PgBouncer.Parameters[k]; got != want {
			t.Errorf("pgbouncer parameter %s = %q, want %q", k, got, want)
		}
	}
}

func TestPoolerRejectsUnknownPoolMode(t *testing.T) {
	// Arrange
	sets := poolerSets()
	sets["pooler.poolMode"] = "statement"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil || !strings.Contains(out, "poolMode") {
		t.Fatalf("rendered with an unsupported poolMode: err=%v out=%s", err, out)
	}
}

func TestPoolerPodsMayReachPostgresAndClientsMayReachThePooler(t *testing.T) {
	// Arrange / Act
	policies := ofKind(render(t, poolerSets()), "NetworkPolicy")

	// Assert
	byName := map[string]k8sObject{}
	for _, p := range policies {
		byName[p.Metadata.Name] = p
	}
	db, ok := byName["postgres"]
	if !ok {
		t.Fatal("no NetworkPolicy for the instances")
	}
	foundPooler := false
	for _, r := range db.Spec.Ingress {
		for _, f := range r.From {
			if f.PodSelector.MatchLabels["cnpg.io/poolerName"] == "postgres-pooler-rw" {
				foundPooler = true
			}
		}
	}
	if !foundPooler {
		t.Errorf("instances do not admit the pooler Pods: %+v", db.Spec.Ingress)
	}
	pool, ok := byName["postgres-pooler-rw"]
	if !ok {
		t.Fatal("no NetworkPolicy for the pooler")
	}
	if pool.Spec.PodSelector.MatchLabels["cnpg.io/poolerName"] != "postgres-pooler-rw" ||
		len(pool.Spec.Ingress) != 2 || pool.Spec.Ingress[0].Ports[0].Port != 5432 || pool.Spec.Ingress[1].Ports[0].Port != 9127 {
		t.Errorf("pooler policy = %+v, want clients on 5432 and Prometheus on 9127 only", pool.Spec)
	}
}

func TestTransactionPoolerIsAnExtraOptInPoolerBesideTheSessionOne(t *testing.T) {
	// Arrange
	sets := poolerSets()
	sets["pooler.transaction.enabled"] = "true"

	// Act
	objs := render(t, sets)

	// Assert: LISTEN and advisory locks stay on the session pooler; services that need neither
	// move to the transaction pooler.
	byName := map[string]k8sObject{}
	for _, p := range ofKind(objs, "Pooler") {
		byName[p.Metadata.Name] = p
	}
	if len(byName) != 2 {
		t.Fatalf("got %d Poolers, want session + transaction", len(byName))
	}
	if byName["postgres-pooler-rw"].Spec.PgBouncer.PoolMode != "session" {
		t.Error("the session pooler must stay in session mode")
	}
	tx, ok := byName["postgres-pooler-tx-rw"]
	if !ok || tx.Spec.PgBouncer.PoolMode != "transaction" {
		t.Fatalf("transaction pooler = %+v, want postgres-pooler-tx-rw in transaction mode", tx)
	}
	policies := map[string]bool{}
	for _, p := range ofKind(objs, "NetworkPolicy") {
		policies[p.Metadata.Name] = true
	}
	if !policies["postgres-pooler-tx-rw"] {
		t.Error("no NetworkPolicy for the transaction pooler")
	}
	foundTx := false
	for _, p := range ofKind(objs, "NetworkPolicy") {
		if p.Metadata.Name == "postgres" {
			for _, r := range p.Spec.Ingress {
				for _, f := range r.From {
					if f.PodSelector.MatchLabels["cnpg.io/poolerName"] == "postgres-pooler-tx-rw" {
						foundTx = true
					}
				}
			}
		}
	}
	if !foundTx {
		t.Error("instances do not admit the transaction pooler Pods")
	}
}

func TestTransactionPoolerNeedsThePoolerEnabled(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["pooler.enabled"] = "false"
	sets["pooler.transaction.enabled"] = "true"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil || !strings.Contains(out, "pooler.transaction") {
		t.Fatalf("rendered a transaction pooler without pooler.enabled: err=%v", err)
	}
}

// docs/todo/scalability-implementation-todo.md 5: the default max_connections (100) is below the
// worst-case pool total, so operators must be able to raise it from values.
func TestPostgresqlParametersAreOmittedByDefault(t *testing.T) {
	cluster := ofKind(render(t, baseSets()), "Cluster")[0]
	if len(cluster.Spec.Postgresql.Parameters) != 0 {
		t.Errorf("parameters = %v, want none", cluster.Spec.Postgresql.Parameters)
	}
}

func TestPostgresqlParametersReachTheCluster(t *testing.T) {
	sets := baseSets()
	sets["postgresql.parameters.max_connections"] = "300"
	cluster := ofKind(render(t, sets), "Cluster")[0]
	if got := cluster.Spec.Postgresql.Parameters["max_connections"]; got != "300" {
		t.Errorf("max_connections = %q, want 300", got)
	}
}

// Asynchronous replicas lose the commits they had not received when the primary's node dies. With one
// instance there is nobody to confirm, and CloudNativePG refuses the setting.
func TestAReplicaConfirmsEveryCommitWhereThereIsOne(t *testing.T) {
	type cluster struct {
		Kind string `yaml:"kind"`
		Spec struct {
			Postgresql struct {
				Synchronous map[string]any `yaml:"synchronous"`
			} `yaml:"postgresql"`
		} `yaml:"spec"`
	}
	for instances, want := range map[string]map[string]any{
		"1": nil,
		// As every highly available tenant Database (services/orchestrator/database_cluster.go).
		"3": {"method": "any", "number": 1, "dataDurability": "preferred"},
	} {
		sets := baseSets()
		sets["instances"] = instances
		out, err := helmTemplate(sets)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, doc := range strings.Split(out, "\n---") {
			var c cluster
			if err := yaml.Unmarshal([]byte(doc), &c); err != nil {
				continue // another kind, whose postgresql field has another shape
			}
			if c.Kind == "Cluster" && !reflect.DeepEqual(c.Spec.Postgresql.Synchronous, want) {
				t.Errorf("%s instances: synchronous = %v, want %v", instances, c.Spec.Postgresql.Synchronous, want)
			}
		}
	}
}

// OPS-04: the backup-freshness alerts read the instance exporter (9187). Without a rule
// admitting Prometheus the scrape is dropped silently and the alert never fires.
func TestMetricsPortIsOpenToPrometheusOnly(t *testing.T) {
	// Arrange / Act
	policies := ofKind(render(t, baseSets()), "NetworkPolicy")

	// Assert
	var db *k8sObject
	for i := range policies {
		if policies[i].Metadata.Name == "postgres" {
			db = &policies[i]
		}
	}
	if db == nil {
		t.Fatal("no NetworkPolicy for the instances")
	}
	found := false
	for _, r := range db.Spec.Ingress {
		for _, p := range r.Ports {
			if p.Port != 9187 {
				continue
			}
			if len(r.From) != 1 || r.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "monitoring" {
				t.Errorf("9187 rule = %+v, want only the monitoring namespace", r)
			}
			found = true
		}
	}
	if !found {
		t.Errorf("no ingress rule opens 9187: %+v", db.Spec.Ingress)
	}
}

// PlatformPostgresPoolerWaiting reads PgBouncer's exporter (9127) of both poolers.
func TestPoolerMetricsPortIsOpenToPrometheusOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["pooler.enabled"] = "true"
	sets["pooler.transaction.enabled"] = "true"

	// Act
	policies := ofKind(render(t, sets), "NetworkPolicy")

	// Assert
	opened := 0
	for _, p := range policies {
		for _, r := range p.Spec.Ingress {
			for _, port := range r.Ports {
				if port.Port != 9127 {
					continue
				}
				opened++
				if len(r.Ports) != 1 || len(r.From) != 1 || r.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "monitoring" {
					t.Errorf("%s: 9127 rule = %+v, want only the monitoring namespace", p.Metadata.Name, r)
				}
			}
		}
	}
	if opened != 2 {
		t.Errorf("%d policies open 9127, want both poolers", opened)
	}
}

func TestMetricsPortStaysClosedWithoutAPrometheusNamespace(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.prometheusNamespace"] = ""

	// Act
	policies := ofKind(render(t, sets), "NetworkPolicy")

	// Assert
	for _, p := range policies {
		for _, r := range p.Spec.Ingress {
			for _, port := range r.Ports {
				if port.Port == 9187 || port.Port == 9127 {
					t.Errorf("%s opens a metrics port with no prometheusNamespace: %+v", p.Metadata.Name, r)
				}
			}
		}
	}
}

func recoverySets() map[string]string {
	sets := backupSets()
	sets["recovery.enabled"] = "true"
	sets["recovery.serverName"] = "postgres"
	sets["backup.serverName"] = "postgres-r1"
	return sets
}

func TestNoRecoveryByDefault(t *testing.T) {
	cluster := ofKind(render(t, backupSets()), "Cluster")[0]

	if cluster.Spec.Bootstrap.Recovery.Source != "" || len(cluster.Spec.ExternalClusters) != 0 {
		t.Errorf("Cluster declares a recovery with recovery.enabled unset: %+v", cluster.Spec.Bootstrap)
	}
	if _, set := cluster.Spec.Plugins[0].Parameters["serverName"]; set {
		t.Error("serverName is set without backup.serverName; the plugin's default is the cluster name")
	}
}

func TestRecoveryReadsTheOldArchiveAndArchivesBesideIt(t *testing.T) {
	sets := recoverySets()
	sets["recovery.targetTime"] = "2026-12-12T03:27:44Z"

	cluster := ofKind(render(t, sets), "Cluster")[0]

	recovery := cluster.Spec.Bootstrap.Recovery
	if recovery.RecoveryTarget.TargetTime != "2026-12-12T03:27:44Z" {
		t.Errorf("targetTime = %q", recovery.RecoveryTarget.TargetTime)
	}
	if len(cluster.Spec.ExternalClusters) != 1 || cluster.Spec.ExternalClusters[0].Name != recovery.Source {
		t.Fatalf("externalClusters = %+v, want the one the recovery names (%q)", cluster.Spec.ExternalClusters, recovery.Source)
	}
	from := cluster.Spec.ExternalClusters[0].Plugin.Parameters
	if from["barmanObjectName"] != "postgres-backups" || from["serverName"] != "postgres" {
		t.Errorf("recovery source = %v, want postgres-backups/postgres", from)
	}
	if got := cluster.Spec.Plugins[0].Parameters["serverName"]; got != "postgres-r1" {
		t.Errorf("archive serverName = %q, want postgres-r1", got)
	}
}

func TestRecoveryWithoutATargetTimeRecoversToTheEndOfTheWAL(t *testing.T) {
	out, err := helmTemplate(recoverySets())

	if err != nil || strings.Contains(out, "recoveryTarget") {
		t.Errorf("want a recovery with no recoveryTarget, got err=%v\n%s", err, out)
	}
}

func TestRecoveryIsRefusedWhereItCouldNotRestoreSafely(t *testing.T) {
	for name, change := range map[string]func(map[string]string){
		"without backups":                    func(s map[string]string) { s["backup.enabled"] = "false" },
		"without a source":                   func(s map[string]string) { delete(s, "recovery.serverName") },
		"archiving into the source":          func(s map[string]string) { s["backup.serverName"] = "postgres" },
		"archiving into the default, source": func(s map[string]string) { delete(s, "backup.serverName") },
	} {
		t.Run(name, func(t *testing.T) {
			sets := recoverySets()
			change(sets)

			if out, err := helmTemplate(sets); err == nil {
				t.Fatalf("rendered:\n%s", out)
			}
		})
	}
}

// AWS refuses a request signed for another region than the bucket's. The ObjectStore takes the region
// from a Secret only, so the chart makes one: it is no secret.
func TestBackupIsSignedForTheBucketsRegion(t *testing.T) {
	// Arrange
	sets := backupSets()
	if _, ok := ofKind(render(t, sets), "ObjectStore")[0].Spec.Configuration.S3Credentials["region"]; ok {
		t.Error("no region is set, yet the ObjectStore names one")
	}
	sets["backup.region"] = "ap-northeast-1"

	// Act
	objs := render(t, sets)
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	ref := ofKind(objs, "ObjectStore")[0].Spec.Configuration.S3Credentials["region"]
	secrets := ofKind(objs, "Secret")
	if ref.Name == "" || ref.Key != "region" || !slices.ContainsFunc(secrets, func(s k8sObject) bool { return s.Metadata.Name == ref.Name }) {
		t.Errorf("region = %+v, want a Secret of the chart (%d rendered)", ref, len(secrets))
	}
	if !strings.Contains(out, `region: "ap-northeast-1"`) {
		t.Error("the Secret does not hold the region")
	}
}
