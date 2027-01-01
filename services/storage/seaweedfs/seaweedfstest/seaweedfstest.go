// Package seaweedfstest starts a real SeaweedFS with an STS role for tests
// that need Storage's credential path (services/storage/seaweedfs and e2e).
package seaweedfstest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	AdminAccessKey = "sts-admin-ak"
	AdminSecretKey = "sts-admin-sk"
	RoleARN        = "arn:aws:iam::role/TenantAccess"
)

const s3Config = `{"identities":[{"name":"admin","credentials":[{"accessKey":"` + AdminAccessKey + `","secretKey":"` + AdminSecretKey + `"}],"actions":["Admin","Read","List","Tagging","Write"]}]}`

// The role itself allows every S3 action: whatever narrowing a test observes
// comes from the session policy the issuer passes, which is the boundary under test.
// Only the admin identity may assume it. With Principal "*" a session credential
// could assume the role again and drop its session policy, which matters now
// that the S3/STS gateway is published to browsers (ADR-0101).
const iamConfig = `{
  "sts": {"tokenDuration": "1h", "maxSessionLength": "12h", "issuer": "minerva-storage", "signingKey": "dGVzdC1zaWduaW5nLWtleS0zMi1ieXRlcy1sb25nLXh4eA=="},
  "policy": {"defaultEffect": "Deny", "storeType": "memory"},
  "roles": [{
    "roleName": "TenantAccess",
    "roleArn": "` + RoleARN + `",
    "trustPolicy": {"Version": "2012-10-17", "Statement": [{"Effect": "Allow", "Principal": {"AWS": "arn:aws:iam::000000000000:user/admin"}, "Action": ["sts:AssumeRole"]}]},
    "attachedPolicies": ["S3Full"]
  }],
  "policies": [{"name": "S3Full", "document": {"Version": "2012-10-17", "Statement": [{"Effect": "Allow", "Action": ["s3:*"], "Resource": ["*"]}]}}]
}`

// StartSTS starts SeaweedFS with credential-based S3 access and an STS role the
// Storage Service may assume, and returns its S3 endpoint.
func StartSTS(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	for name, body := range map[string]string{"s3.json": s3Config, "iam.json": iamConfig} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Image:        "chrislusf/seaweedfs:4.59",
		Cmd:          []string{"server", "-s3", "-dir=/data", "-volume.max=40", "-s3.config=/cfg/s3.json", "-s3.iam.config=/cfg/iam.json"},
		ExposedPorts: []string{"8333/tcp"},
		Files: []testcontainers.ContainerFile{
			{HostFilePath: filepath.Join(dir, "s3.json"), ContainerFilePath: "/cfg/s3.json", FileMode: 0o644},
			{HostFilePath: filepath.Join(dir, "iam.json"), ContainerFilePath: "/cfg/iam.json", FileMode: 0o644},
		},
		WaitingFor: wait.ForListeningPort("8333/tcp").WithStartupTimeout(2 * time.Minute),
		Started:    true,
	})
	if err != nil {
		t.Fatalf("start seaweedfs container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate seaweedfs container: %v", err)
		}
	})
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "8333/tcp")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}
	return fmt.Sprintf("http://%s:%s", host, port.Port())
}
