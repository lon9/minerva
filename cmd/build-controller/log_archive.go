package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/svcauth"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/build"
)

// logArchiveConfig is what archiving Build logs to the system log bucket needs.
// The Hydra client is the Build service's trusted system service, so Storage
// derives the bucket sys-build-logs from its verified name (ADR-0092).
type logArchiveConfig struct {
	StoragePlatformAdminAddr string
	S3Endpoint               string
	HydraTokenURL            string
	HydraClientID            string
	HydraClientSecret        string
}

// loadLogArchiveConfig reads the log archive settings. Unset means disabled
// (nil, Build logs are not archived); a partial setting is an error so a typo
// cannot silently turn archiving off.
func loadLogArchiveConfig(getenv func(string) string) (*logArchiveConfig, error) {
	cfg := &logArchiveConfig{}
	fields := []struct {
		key string
		dst *string
	}{
		{"BUILD_CONTROLLER_STORAGE_PLATFORM_ADMIN_ADDR", &cfg.StoragePlatformAdminAddr},
		{"BUILD_CONTROLLER_LOGS_S3_ENDPOINT", &cfg.S3Endpoint},
		{"BUILD_CONTROLLER_HYDRA_TOKEN_URL", &cfg.HydraTokenURL},
		{"BUILD_CONTROLLER_HYDRA_CLIENT_ID", &cfg.HydraClientID},
		{"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET", &cfg.HydraClientSecret},
	}
	var set int
	var missing []string
	for _, f := range fields {
		if *f.dst = getenv(f.key); *f.dst != "" {
			set++
		} else {
			missing = append(missing, f.key)
		}
	}
	switch set {
	case 0:
		return nil, nil
	case len(fields):
	default:
		return nil, fmt.Errorf("log archive settings are all-or-nothing: %s is required", strings.Join(missing, ", "))
	}
	for _, f := range []struct{ key, value string }{
		{"BUILD_CONTROLLER_LOGS_S3_ENDPOINT", cfg.S3Endpoint},
		{"BUILD_CONTROLLER_HYDRA_TOKEN_URL", cfg.HydraTokenURL},
	} {
		if u, err := url.Parse(f.value); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("%s: %q must be an http(s) URL", f.key, f.value)
		}
	}
	return cfg, nil
}

// sourceFetchURL reads the optional address Build Pods connect to for uploaded sources.
func sourceFetchURL(getenv func(string) string) (string, error) {
	const key = "BUILD_CONTROLLER_SOURCE_FETCH_URL"
	value := getenv(key)
	if value == "" {
		return "", nil
	}
	if u, err := url.Parse(value); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("%s: %q must be an http(s) origin without a path", key, value)
	}
	return value, nil
}

// newLogArchive builds the Pod log reader and the bucket-backed log store.
func newLogArchive(ctx context.Context, cfg *logArchiveConfig, restCfg *rest.Config, trust *platformtls.Trust) (build.PodLogReader, build.LogStore, *build.SourceStore, error) {
	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create clientset: %w", err)
	}
	storageClient, err := svcauth.DialClient(trust.Context(ctx), cfg.StoragePlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		storagev1.NewStoragePlatformAdminServiceClient, trust.DialOptions()...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("dial storage platform admin: %w", err)
	}
	var storeOpts []build.S3LogStoreOption
	if trust != nil {
		// No timeout of its own: the S3 client bounds each request with its context.
		storeOpts = append(storeOpts, build.WithS3HTTPClient(trust.HTTPClient(0)))
	}
	return build.NewKubePodLogReader(clientset), build.NewS3LogStore(storageClient, cfg.S3Endpoint, storeOpts...), build.NewSourceStore(storageClient), nil
}
