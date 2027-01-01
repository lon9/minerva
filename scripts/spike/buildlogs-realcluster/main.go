// Command buildlogs-realcluster checks the Build log archive against a real
// cluster: a finished Pod's logs are read through the Kubernetes API
// (build.KubePodLogReader), stored in the build service's system bucket
// sys-build-logs through the real StoragePlatformAdminService handler backed by
// real SeaweedFS (EnsureSystemBucket + STS credentials from
// GetSystemBucketCredentials, via build.S3LogStore), read back, and deleted.
//
// Only the ForwardAuth hop is replaced: the client sends the trusted-system-
// service headers Traefik would inject after authenticating build-controller.
//
// Prerequisites (see deploy/helm/seaweedfs/README.md): SeaweedFS and its
// seaweedfs-s3 Secret are applied, the S3 gateway is reachable at
// SPIKE_S3_ENDPOINT (kubectl -n paas-storage port-forward svc/seaweedfs-s3
// 8333), and a finished Pod exists at SPIKE_POD_NAMESPACE/SPIKE_POD_NAME.
//
//	SPIKE_S3_ENDPOINT=http://127.0.0.1:8333 SPIKE_S3_ACCESS_KEY=... \
//	SPIKE_S3_SECRET_KEY=... SPIKE_STS_ROLE_ARN=arn:aws:iam::role/TenantAccess \
//	SPIKE_POD_NAMESPACE=... SPIKE_POD_NAME=... \
//	go run ./scripts/spike/buildlogs-realcluster
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/proto/paas/storage/v1/storagev1connect"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

const callerService = "build"

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatalf("FAIL: %v", err)
	}
	fmt.Println("OK: Pod log archived to sys-build-logs through StoragePlatformAdminService, read back identically, deleted")
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("%s is required", key)
	}
	return v
}

// asBuildController stamps the headers ForwardAuth injects for a trusted
// system service named "build".
func asBuildController() grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx = metadata.AppendToOutgoingContext(ctx,
			forwardauth.HeaderPrincipalID, "spike-build-controller",
			forwardauth.HeaderPrincipalType, "service_account",
			forwardauth.HeaderPrincipalTrustedSystemService, "true",
			forwardauth.HeaderPrincipalServiceName, callerService)
		return invoker(ctx, method, req, reply, cc, opts...)
	})
}

func run(ctx context.Context) error {
	endpoint := mustEnv("SPIKE_S3_ENDPOINT")
	accessKey, secretKey := mustEnv("SPIKE_S3_ACCESS_KEY"), mustEnv("SPIKE_S3_SECRET_KEY")
	podNamespace, podName := mustEnv("SPIKE_POD_NAMESPACE"), mustEnv("SPIKE_POD_NAME")

	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey})
	if err != nil {
		return err
	}
	issuer, err := seaweedfs.NewSTSIssuer(seaweedfs.STSConfig{
		Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey, RoleARN: mustEnv("SPIKE_STS_ROLE_ARN"),
	})
	if err != nil {
		return err
	}
	rpc := connect.NewServer()
	storagev1connect.RegisterStoragePlatformAdminServiceHandler(rpc,
		storage.NewPlatformServer(storage.NewSystemBucketService(backend, issuer)))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	// build-controller reaches Storage over gRPC (svcauth.DialClient), which
	// the Connect handler serves over HTTP/2 cleartext here.
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	defer srv.Close()
	conn, err := grpc.NewClient(strings.TrimPrefix(srv.URL, "http://"),
		grpc.WithTransportCredentials(insecure.NewCredentials()), asBuildController())
	if err != nil {
		return fmt.Errorf("dial storage platform: %w", err)
	}
	defer conn.Close()
	platform := storagev1.NewStoragePlatformAdminServiceClient(conn)

	clientset, err := kubernetes.NewForConfig(ctrl.GetConfigOrDie())
	if err != nil {
		return fmt.Errorf("clientset: %w", err)
	}
	logs, err := build.NewKubePodLogReader(clientset).PodLogs(ctx, podNamespace, podName)
	if err != nil {
		return fmt.Errorf("read pod logs: %w", err)
	}
	if len(logs) == 0 {
		return errors.New("pod produced an empty log")
	}
	fmt.Printf("read %d bytes of Pod log:\n%s", len(logs), logs)

	store := build.NewS3LogStore(platform, endpoint)
	key := fmt.Sprintf("%s/%s-spike-%d.log", podNamespace, podName, time.Now().UnixNano())

	ref, err := store.Put(ctx, key, logs)
	if err != nil {
		return fmt.Errorf("put: %w", err)
	}
	fmt.Println("logsRef:", ref)
	if want := "s3://sys-build-logs/" + key; ref != want {
		return fmt.Errorf("logsRef = %q, want %q", ref, want)
	}
	got, err := store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("get: %w", err)
	}
	if !bytes.Equal(got, logs) {
		return fmt.Errorf("read back %d bytes that differ from the %d archived", len(got), len(logs))
	}
	if err := store.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	if _, err := store.Get(ctx, key); !errors.Is(err, build.ErrLogNotFound) {
		return fmt.Errorf("get after Delete: err=%v, want ErrLogNotFound", err)
	}
	if err := store.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete of a missing object must succeed: %w", err)
	}

	// The bucket name comes from the caller identity, never from the request,
	// so a re-ensure lands in the caller's own namespace.
	again, err := platform.EnsureSystemBucket(ctx, &storagev1.EnsureSystemBucketRequest{Purpose: "logs"})
	if err != nil {
		return fmt.Errorf("EnsureSystemBucket (idempotent re-ensure): %w", err)
	}
	if !strings.HasPrefix(again.GetBucketName(), "sys-"+callerService+"-") {
		return fmt.Errorf("bucket %q is not in the caller's namespace", again.GetBucketName())
	}
	return nil
}
