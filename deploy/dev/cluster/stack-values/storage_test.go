package stackvalues

import (
	"os"
	"strings"
	"testing"
)

// storage-controller publishes bucket.failed as the Storage Service: it shares storage-admin's
// trusted ServiceAccount, so bootstrap.sh writes that client id into both releases.
func TestStorageControllerNotifiesAsTheStorageService(t *testing.T) {
	_, v := execRelease(t, "storage-controller")
	for path, want := range map[string]string{
		"notification.workerAddr":    "notification-worker.notification.svc.cluster.local:9097",
		"notification.sourceService": "storage",
		"hydra.tokenURL":             "http://hydra-public.hydra.svc.cluster.local:4444/oauth2/token",
		"hydra.clientSecretRef.name": "storage-admin-hydra-client",
		"hydra.clientSecretRef.key":  "secret",
	} {
		if got := lookup(v, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "storage-controller:storage:storage-admin-hydra-client") {
		t.Error("bootstrap.sh does not write storage-controller's Hydra client id")
	}
}
