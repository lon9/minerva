// Package storageendpoint guards the one-place switch for where the Platform's
// S3 consumers talk to SeaweedFS (storage-cluster-separation-design.md 4.1):
// global.storage.internalS3Endpoint reaches every chart that reads the object
// store, and a chart's own endpoint still wins over it.
package storageendpoint

import (
	"os/exec"
	"strings"
	"testing"
)

const (
	sharedEndpoint = "https://s3.storage.example:8333"
	ownEndpoint    = "http://own-override.example:8333"
	globalKey      = "global.storage.internalS3Endpoint"
)

type consumer struct {
	chart string
	// sets turns the chart's endpoint on without giving it an endpoint.
	sets map[string]string
	// ownKey is the chart's own endpoint value, which overrides the shared one.
	ownKey string
}

var consumers = []consumer{
	{"storage-cell", map[string]string{
		"publicS3Endpoint":               "https://s3.example.com",
		"credentialsSecretRef.name":      "storage-cell-default",
		"credentialsSecretRef.namespace": "storage",
	}, "s3Endpoint"},
	{"zot", map[string]string{
		"image.repository": "ghcr.io/project-zot/zot", "image.tag": "v2.1.24",
		"credentialsSidecar.image.repository":         "registry.example/minerva/registry-s3-credentials",
		"credentialsSidecar.image.tag":                "v0.0.1",
		"credentialsSidecar.storagePlatformAdminAddr": "storage-admin.storage.svc:8102",
		"credentialsSidecar.hydra.tokenURL":           "http://hydra-public.paas-iam.svc:4444/oauth2/token",
		"token.realm":                                 "https://registry.minerva.example/token",
		"token.service":                               "registry.minerva.example",
	}, "s3.regionEndpoint"},
	{"postgres", map[string]string{
		"imageName": "ghcr.io/cloudnative-pg/postgresql:18-standard-trixie", "storage.size": "100Gi", "storage.storageClassName": "fast",
		"backup.enabled": "true", "backup.bucket": "sys-database-backups", "backup.credentialsSecret": "pg-backup",
	}, "backup.endpointURL"},
	{"backup-replicator", map[string]string{
		"clusterName": "c1", "source.credentialsSecret": "src", "source.buckets": "{sys-database-backups}",
		"destination.endpointURL": "https://offsite.example", "destination.bucket": "replica",
		"destination.credentialsSecret": "dst",
	}, "source.endpointURL"},
	{"build-admin", map[string]string{
		"networkPolicy.traefikNamespace": "traefik",
		"image.repository":               "registry.example/minerva/build-admin", "image.tag": "v0.0.1",
		"jwt.jwksURL": "https://platform.example.com/.well-known/jwks.json",
		"jwt.issuer":  "https://platform.example.com/", "jwt.audience": "minerva-gateway",
		"config.iamPlatformAdminAddr": "iam-admin.paas-system:9096", "config.projectAddr": "https://platform.example.com",
		"hydra.tokenURL": "https://platform.example.com/oauth2/token", "hydra.clientID": "build-admin",
		"hydra.clientSecretRef.name": "build-admin-hydra", "hydra.clientSecretRef.key": "client-secret",
		"config.storagePlatformAdminAddr": "storage-admin.paas-system:8102",
	}, "config.logsS3Endpoint"},
	{"build-controller", map[string]string{
		"image.repository": "registry.example/minerva/build-controller", "image.tag": "v0.0.1",
		"config.registryHost": "registry.example:5000", "config.buildkitImage": "moby/buildkit:rootless",
		"config.buildpacksImage":    "buildpacksio/lifecycle:0.20",
		"config.buildpacksRunImage": "index.docker.io/paketobuildpacks/run-jammy-base:latest",
		"config.gitImage":           "alpine/git:v2.56.1", "config.pushImage": "gcr.io/go-containerregistry/crane:debug",
		"hydra.tokenURL": "https://platform.example/oauth2/token", "hydra.clientID": "build-controller-c1",
		"hydra.clientSecretRef.name": "build-controller-hydra", "hydra.clientSecretRef.key": "client-secret",
		"logArchive.storagePlatformAdminAddr": "storage-admin.paas-system:8102",
	}, "logArchive.s3Endpoint"},
	{"audit-admin", map[string]string{
		"networkPolicy.traefikNamespace": "traefik",
		"image.repository":               "registry.example/minerva/audit-admin", "image.tag": "v0.0.1",
		"jwt.jwksURL": "https://platform.example.com/.well-known/jwks.json",
		"jwt.issuer":  "https://platform.example.com/", "jwt.audience": "minerva-gateway",
		"database.urlSecretRef.name": "audit-database", "database.urlSecretRef.key": "url",
		"clickhouse.runtimeDsnSecretRef.name": "audit-clickhouse", "clickhouse.runtimeDsnSecretRef.key": "runtime-dsn",
		"clickhouse.migrateDsnSecretRef.name": "audit-clickhouse", "clickhouse.migrateDsnSecretRef.key": "migrate-dsn",
		"hydra.tokenURL": "https://platform.example.com/oauth2/token", "hydra.clientID": "audit-log-service",
		"hydra.clientSecretRef.name": "audit-hydra", "hydra.clientSecretRef.key": "client-secret",
		"archiveJob.enabled":                  "true",
		"archiveJob.signingKeySecretRef.name": "audit-signing",
		"archiveJob.signingKeySecretRef.key":  "key",
		"archive.storageAddr":                 "storage-admin.storage.svc:8102",
		"archive.iamPlatformAdminAddr":        "iam-admin.iam.svc:8083",
	}, "archiveJob.s3Endpoint"},
}

func render(t *testing.T, c consumer, extra map[string]string) string {
	t.Helper()
	args := []string{"template", "r", "../" + c.chart, "-n", "paas-system"}
	for k, v := range c.sets {
		args = append(args, "--set", k+"="+v)
	}
	for k, v := range extra {
		args = append(args, "--set", k+"="+v)
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: helm template failed: %v\n%s", c.chart, err, out)
	}
	return string(out)
}

func TestSharedEndpointReachesEveryConsumer(t *testing.T) {
	for _, c := range consumers {
		t.Run(c.chart, func(t *testing.T) {
			out := render(t, c, map[string]string{globalKey: sharedEndpoint})
			if !strings.Contains(out, sharedEndpoint) {
				t.Errorf("%s does not use %s", c.chart, globalKey)
			}
		})
	}
}

func TestOwnEndpointWinsOverTheSharedOne(t *testing.T) {
	for _, c := range consumers {
		t.Run(c.chart, func(t *testing.T) {
			out := render(t, c, map[string]string{globalKey: sharedEndpoint, c.ownKey: ownEndpoint})
			if !strings.Contains(out, ownEndpoint) {
				t.Errorf("%s ignores its own %s", c.chart, c.ownKey)
			}
			if strings.Contains(out, sharedEndpoint) {
				t.Errorf("%s still uses the shared endpoint beside its own %s", c.chart, c.ownKey)
			}
		})
	}
}
