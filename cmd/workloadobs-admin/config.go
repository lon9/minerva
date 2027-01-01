package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/workloadobs"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8108 and 9095-9097 are taken.
	defaultHTTPAddr                = ":8109"
	defaultServiceOperatorHTTPAddr = ":8110"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Workload Observability is registered under
	// as a trusted system service.
	defaultAuditSourceService = "workloadobs"

	// Where each workload cluster runs the two backends. The names match
	// deploy/helm/prometheus and deploy/helm/flagger (monitoring/prometheus).
	defaultBackendNamespace    = "monitoring"
	defaultVictoriaLogsService = "victorialogs"
	defaultVictoriaLogsPort    = "9428"
	defaultPrometheusService   = "prometheus"
	defaultPrometheusPort      = "9090"
)

// proxyPart is what a namespace or Service name may be (a DNS label) and
// portPart what a port may be. They go straight into the apiserver's service
// proxy path, so anything else (a "/" or "?") could reach a Service the
// credential's RBAC does not name.
var (
	proxyPart = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	portPart  = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// config holds cmd/workloadobs-admin's env-derived wiring. The workload
// clusters are configured like every admin service's: PLATFORM_KUBE_CLUSTERS_DIR,
// or KUBECONFIG / the in-cluster config for the default single cluster
// (kubeclient.NewRegistryFromEnv).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// Project Service and IAM should reach it, so this listener must never sit
	// behind the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to
	// self-grant project.environments.reader (ADR-0059 Decision 2).
	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API address, used for
	// GetEnvironment to confirm an Environment belongs to the Project and to
	// find its workload cluster (ADR-0097).
	ProjectAddr string
	// ApplicationPlatformAddr and FunctionPlatformAddr are the internal Platform
	// listeners used to confirm a requested Application / Function exists, so an
	// unknown one is NOT_FOUND rather than an empty result (IMP-40). Both or
	// neither: unset turns the check off.
	ApplicationPlatformAddr string
	FunctionPlatformAddr    string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Workload
	// Observability as its own trusted ServiceAccount (Client Credentials Grant).
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit recording off.
	// AuditSourceService is the source_service sent, compared exactly by the writer with the
	// registered service_name.
	AuditWriterAddr    string
	AuditSourceService string

	// VictoriaLogs and Prometheus are the Services reached through each
	// workload cluster's apiserver service proxy (ADR-0099).
	VictoriaLogs workloadobs.ProxyTarget
	Prometheus   workloadobs.ProxyTarget

	Limits workloadobs.Limits

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("WORKLOADOBS_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("WORKLOADOBS_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("WORKLOADOBS_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("WORKLOADOBS_ADMIN_PROJECT_ADDR"),
		ApplicationPlatformAddr:  getenv("WORKLOADOBS_ADMIN_APPLICATION_PLATFORM_ADDR"),
		FunctionPlatformAddr:     getenv("WORKLOADOBS_ADMIN_FUNCTION_PLATFORM_ADDR"),
		HydraTokenURL:            getenv("WORKLOADOBS_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("WORKLOADOBS_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("WORKLOADOBS_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("WORKLOADOBS_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("WORKLOADOBS_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("WORKLOADOBS_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		VictoriaLogs: workloadobs.ProxyTarget{
			Namespace: envOr("WORKLOADOBS_ADMIN_VICTORIALOGS_NAMESPACE", defaultBackendNamespace),
			Service:   envOr("WORKLOADOBS_ADMIN_VICTORIALOGS_SERVICE", defaultVictoriaLogsService),
			Port:      envOr("WORKLOADOBS_ADMIN_VICTORIALOGS_PORT", defaultVictoriaLogsPort),
		},
		Prometheus: workloadobs.ProxyTarget{
			Namespace: envOr("WORKLOADOBS_ADMIN_PROMETHEUS_NAMESPACE", defaultBackendNamespace),
			Service:   envOr("WORKLOADOBS_ADMIN_PROMETHEUS_SERVICE", defaultPrometheusService),
			Port:      envOr("WORKLOADOBS_ADMIN_PROMETHEUS_PORT", defaultPrometheusPort),
		},
	}

	var missing []string
	for _, name := range []string{
		"WORKLOADOBS_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "WORKLOADOBS_ADMIN_PROJECT_ADDR",
		"WORKLOADOBS_ADMIN_HYDRA_TOKEN_URL", "WORKLOADOBS_ADMIN_HYDRA_CLIENT_ID", "WORKLOADOBS_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if (cfg.ApplicationPlatformAddr == "") != (cfg.FunctionPlatformAddr == "") {
		return config{}, fmt.Errorf("workloadobs-admin: WORKLOADOBS_ADMIN_APPLICATION_PLATFORM_ADDR and WORKLOADOBS_ADMIN_FUNCTION_PLATFORM_ADDR must be set together")
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("workloadobs-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("workloadobs-admin: WORKLOADOBS_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	if err := validateTarget("VICTORIALOGS", cfg.VictoriaLogs); err != nil {
		return config{}, err
	}
	if err := validateTarget("PROMETHEUS", cfg.Prometheus); err != nil {
		return config{}, err
	}
	limits, err := loadLimits(getenv)
	if err != nil {
		return config{}, err
	}
	cfg.Limits = limits

	timeout := defaultShutdownTimeout
	if raw := getenv("WORKLOADOBS_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("workloadobs-admin: invalid WORKLOADOBS_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout
	return cfg, nil
}

func validateTarget(name string, t workloadobs.ProxyTarget) error {
	for _, check := range []struct {
		field, value string
		re           *regexp.Regexp
	}{{"NAMESPACE", t.Namespace, proxyPart}, {"SERVICE", t.Service, proxyPart}, {"PORT", t.Port, portPart}} {
		if !check.re.MatchString(check.value) {
			return fmt.Errorf("workloadobs-admin: invalid WORKLOADOBS_ADMIN_%s_%s %q: must be a DNS label (a port number for PORT)", name, check.field, check.value)
		}
	}
	return nil
}

// loadLimits applies the optional overrides to DefaultLimits. Every value must
// be positive. The log defaults are lowered to a lowered maximum so the default
// is never above the cap.
func loadLimits(getenv func(string) string) (workloadobs.Limits, error) {
	l := workloadobs.DefaultLimits()
	ints := []struct {
		name string
		dst  *int
	}{
		{"WORKLOADOBS_ADMIN_LOG_MAX_LINES", &l.LogMaxLines},
		{"WORKLOADOBS_ADMIN_FOLLOW_PER_PROJECT", &l.FollowPerProject},
	}
	durations := []struct {
		name string
		dst  *time.Duration
	}{
		{"WORKLOADOBS_ADMIN_LOG_MAX_RANGE", &l.LogMaxRange},
		{"WORKLOADOBS_ADMIN_QUERY_TIMEOUT", &l.QueryTimeout},
		{"WORKLOADOBS_ADMIN_FOLLOW_MAX", &l.FollowMaxDuration},
		{"WORKLOADOBS_ADMIN_METRICS_MAX_RANGE", &l.MetricsMaxRange},
		{"WORKLOADOBS_ADMIN_METRICS_MIN_STEP", &l.MetricsMinStep},
	}
	for _, e := range ints {
		if raw := getenv(e.name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				return workloadobs.Limits{}, fmt.Errorf("workloadobs-admin: invalid %s %q: must be a positive integer", e.name, raw)
			}
			*e.dst = n
		}
	}
	for _, e := range durations {
		if raw := getenv(e.name); raw != "" {
			d, err := time.ParseDuration(raw)
			if err != nil || d <= 0 {
				return workloadobs.Limits{}, fmt.Errorf("workloadobs-admin: invalid %s %q: must be a positive duration such as 30s", e.name, raw)
			}
			*e.dst = d
		}
	}
	l.LogDefaultLines = min(l.LogDefaultLines, l.LogMaxLines)
	l.LogDefaultRange = min(l.LogDefaultRange, l.LogMaxRange)
	return l, nil
}
