package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakePlatformRegistry struct {
	registryv1.UnimplementedRegistryServiceServer
	mu      sync.Mutex
	deleted []string
}

func (f *fakePlatformRegistry) DeleteTag(_ context.Context, in *registryv1.DeleteTagRequest) (*registryv1.DeleteTagResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, in.GetTagName())
	return &registryv1.DeleteTagResponse{}, nil
}

type fakePlatformStorage struct {
	storagev1.UnimplementedStoragePlatformAdminServiceServer
}

func (fakePlatformStorage) EnsureSystemBucket(context.Context, *storagev1.EnsureSystemBucketRequest) (*storagev1.EnsureSystemBucketResponse, error) {
	return &storagev1.EnsureSystemBucketResponse{BucketName: "sys-build-logs"}, nil
}

func (fakePlatformStorage) GetSystemBucketCredentials(context.Context, *storagev1.GetSystemBucketCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId: "AKIA", SecretAccessKey: "secret", SessionToken: "tok",
		ExpireTime: timestamppb.New(time.Now().Add(time.Hour)), PhysicalBucket: "sys-build-logs",
	}, nil
}

// In a workload cluster every Platform connection of build-controller (token, gRPC, S3) goes to the
// workload entryPoint, which only the installation's private CA vouches for.
func TestPlatformConnectionsTrustThePrivateCA(t *testing.T) {
	// Arrange
	var s3Uploads int
	platform, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "token_type": "Bearer", "expires_in": 3600})
			return
		}
		s3Uploads++
	}))
	registry := &fakePlatformRegistry{}
	addr := platformtlstest.GRPC(t, platform, func(s *grpc.Server) {
		registryv1.RegisterRegistryServiceServer(s, registry)
		storagev1.RegisterStoragePlatformAdminServiceServer(s, fakePlatformStorage{})
	})
	trust, err := platformtls.Load(caFile)
	if err != nil {
		t.Fatal(err)
	}
	tokenURL := platform.URL + "/oauth2/token"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	// Act
	deleter, err := newTagDeleter(ctx, &tagDeleterConfig{RegistryAdminAddr: addr, HydraTokenURL: tokenURL, HydraClientID: "id", HydraClientSecret: "s"}, trust)
	if err != nil {
		t.Fatal(err)
	}
	deleteErr := deleter.DeleteTag(ctx, "p", "repo", "v1")

	_, store, _, err := newLogArchive(ctx, &logArchiveConfig{StoragePlatformAdminAddr: addr, S3Endpoint: platform.URL, HydraTokenURL: tokenURL, HydraClientID: "id", HydraClientSecret: "s"},
		&rest.Config{Host: "http://127.0.0.1:1"}, trust)
	if err != nil {
		t.Fatal(err)
	}
	_, putErr := store.Put(ctx, "p/b.log", []byte("log"))

	// Assert
	if deleteErr != nil || len(registry.deleted) != 1 {
		t.Errorf("DeleteTag: err = %v, deleted = %v", deleteErr, registry.deleted)
	}
	if putErr != nil || s3Uploads != 1 {
		t.Errorf("Put: err = %v, uploads = %d", putErr, s3Uploads)
	}
}
