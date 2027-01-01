package build_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	"github.com/lon9/minerva/services/build"
)

// A workload cluster's build-controller archives logs through the Platform's workload entryPoint.
func TestS3LogStore_withATrustingClientUploadsBehindAPrivateCA(t *testing.T) {
	// Arrange
	var uploads int
	srv, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		uploads++
		w.WriteHeader(http.StatusOK)
	}))
	trust, err := platformtls.Load(caFile)
	if err != nil {
		t.Fatal(err)
	}
	store := build.NewS3LogStore(&fakeStorageClient{bucketName: "sys-build-logs"}, srv.URL,
		build.WithS3HTTPClient(trust.HTTPClient(5*time.Second)))

	// Act
	_, err = store.Put(context.Background(), "p/b.log", []byte("log"))

	// Assert
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if uploads != 1 {
		t.Errorf("uploads = %d, want 1", uploads)
	}
}
