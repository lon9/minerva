package stackvalues

// iam-authz admits a gRPC caller only from the namespaces in grpcCallerNamespaces. A service
// whose node agent socket is unreachable falls back to dialing iam-authz:9095 directly
// (pkg/authz), and is denied everything (fail closed) when its namespace is missing there.

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

func authzCallerNamespaces(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("iam-authz.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		NetworkPolicy struct {
			GRPCCallerNamespaces []string `yaml:"grpcCallerNamespaces"`
		} `yaml:"networkPolicy"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, ns := range v.NetworkPolicy.GRPCCallerNamespaces {
		got[ns] = true
	}
	return got
}

func TestIamAuthzAdmitsEveryServiceThatChecksPermissions(t *testing.T) {
	// Arrange: services that call pkg/authz.
	admitted := authzCallerNamespaces(t)

	for _, svc := range []string{"secret-admin", "kv-admin", "database-admin", "pubsub-admin", "storage-admin"} {
		// Act
		r, _ := execRelease(t, svc)

		// Assert
		if !admitted[r.namespace] {
			t.Errorf("%s runs in namespace %q, which networkPolicy.grpcCallerNamespaces of iam-authz.yaml does not list: its permission checks time out and every call is denied", svc, r.namespace)
		}
	}
}
