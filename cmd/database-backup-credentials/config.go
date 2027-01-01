package main

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// defaultHealthAddr serves /healthz and /readyz for the Deployment's probes.
const defaultHealthAddr = ":8081"

// config holds cmd/database-backup-credentials's env-derived wiring. The Hydra client is
// database-admin's: the bucket namespace follows the verified service name, so only the
// "database" service reaches sys-database-backups (ADR-0092 Decision 3).
type config struct {
	StoragePlatformAdminAddr string
	HydraTokenURL            string
	HydraClientID            string
	HydraClientSecret        string

	// ObjectStoreName and SecretName are the Orchestrator's PLATFORM_DATABASE_BACKUP_OBJECT_STORE
	// and PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET, under the same variable names so one Helm
	// value feeds both.
	ObjectStoreName string
	SecretName      string

	HealthAddr string

	// PlatformCAFile is set in a workload-only cluster (pkg/platformtls).
	PlatformCAFile string
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		StoragePlatformAdminAddr: getenv("DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET"),
		ObjectStoreName:          getenv("PLATFORM_DATABASE_BACKUP_OBJECT_STORE"),
		SecretName:               getenv("PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET"),
		HealthAddr:               defaultHealthAddr,
		PlatformCAFile:           getenv("DATABASE_BACKUP_CREDENTIALS_PLATFORM_CA_FILE"),
	}
	if v := getenv("DATABASE_BACKUP_CREDENTIALS_HEALTH_ADDR"); v != "" {
		cfg.HealthAddr = v
	}

	var missing []string
	for name, value := range map[string]string{
		"DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": cfg.StoragePlatformAdminAddr,
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL":             cfg.HydraTokenURL,
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_ID":             cfg.HydraClientID,
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET":         cfg.HydraClientSecret,
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE":                   cfg.ObjectStoreName,
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET":             cfg.SecretName,
	} {
		if value == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("database-backup-credentials: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if u, err := url.Parse(cfg.HydraTokenURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return config{}, fmt.Errorf("database-backup-credentials: DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL %q must be an absolute http(s) URL", cfg.HydraTokenURL)
	}
	// svcauth takes a gRPC target; a scheme in it only fails at the first RPC.
	host, port, err := net.SplitHostPort(cfg.StoragePlatformAdminAddr)
	if err != nil || host == "" || port == "" || strings.Contains(cfg.StoragePlatformAdminAddr, "/") {
		return config{}, fmt.Errorf("database-backup-credentials: DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR %q must be host:port such as storage-admin.paas-storage.svc:8102, not a URL", cfg.StoragePlatformAdminAddr)
	}
	for name, value := range map[string]string{
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE":       cfg.ObjectStoreName,
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET": cfg.SecretName,
	} {
		if errs := validation.IsDNS1123Subdomain(value); len(errs) > 0 {
			return config{}, fmt.Errorf("database-backup-credentials: %s %q is not a Kubernetes name: %s", name, value, errs[0])
		}
	}
	return cfg, nil
}
