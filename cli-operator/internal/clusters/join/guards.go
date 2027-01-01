package join

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/secretref"
)

// repoFiles are what join reads from the repository.
var repoFiles = []string{
	workloadHelmfile, sharedHelmfile, platformHelmfile, versionsFile, certManagerValues, mtlsManifest, wildcardIssuer, wildcardCertificate,
	customDomainsIssuer, natsHelmfile, workloadReleases, kubeClusterReleases,
	knativeSettings + "config-features.yaml", knativeSettings + "config-autoscaler.yaml", knativeSettings + "config-observability.yaml",
}

// guards are what must hold before anything is changed. They all only read,
// and all run, so that one run names everything that is missing.
func (r *run) guards(ctx context.Context) (checks preflight.Report, ready bool) {
	for _, g := range []struct {
		name string
		fn   func(ctx context.Context) (string, error)
	}{
		{"guard.repository", r.guardRepository},
		{"guard.values-layers", r.guardValuesLayers},
		{"guard.secrets", r.guardSecrets},
		{"guard.preflight", r.guardPreflight},
		{"guard.values", r.guardValues},
		{"guard.endpoints", r.guardEndpoints},
		{"guard.nodes", r.guardNodes},
		{"guard.platform-certificates", r.guardPlatformCertificates},
		{"guard.platform-layers", r.guardPlatformLayers},
		{"guard.platform-connections", r.guardPlatformConnections},
		{"guard.connected-clusters", r.guardConnectedClusters},
		{"guard.orchestrators", r.guardOrchestrators},
		{"guard.tenant-nats", r.guardTenantNATS},
	} {
		checks = append(checks, outcome(g.name)(g.fn(ctx)))
	}
	return checks, checks.Err() == nil
}

func (r *run) guardRepository(context.Context) (string, error) {
	var problems []error
	for _, name := range repoFiles {
		if _, err := os.Stat(r.repoPath(name)); err != nil {
			problems = append(problems, fmt.Errorf("--repo must be a checkout of this repository: %w", err))
		}
	}
	return r.opts.RepoDir, errors.Join(problems...)
}

// guardValuesLayers checks the layers that are the operator's to write: what
// differs per installation, such as where the images are.
func (r *run) guardValuesLayers(context.Context) (string, error) {
	var problems []error
	for _, layer := range []string{"base", "shared"} {
		dir := filepath.Join(r.cfg.ValuesDir, layer)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			problems = append(problems, fmt.Errorf("%s must be a directory: the %s values layer is the operator's to provide", dir, layer))
		}
	}
	return "base and shared are there", errors.Join(problems...)
}

type resolvedSecrets struct {
	dnsToken, alertmanagerWebhook string
	// registryPullToken is for the nodes of a k3s cluster.
	registryPullToken string
}

// pullTokenForm is that of a token that needs no quoting anywhere.
var pullTokenForm = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// guardSecrets reads the secrets join stores in the cluster. Its errors never
// echo a value.
func (r *run) guardSecrets(ctx context.Context) (string, error) {
	resolver := secretref.NewResolver()
	dns, dnsErr := resolver.Resolve(ctx, r.cfg.Secrets.DNSToken)
	if dnsErr != nil {
		dnsErr = fmt.Errorf("secrets.dnsToken: %w", dnsErr)
	}
	webhook, webhookErr := resolver.Resolve(ctx, r.cfg.Secrets.AlertmanagerWebhook)
	if webhookErr != nil {
		webhookErr = fmt.Errorf("secrets.alertmanagerWebhook: %w", webhookErr)
	} else if u, err := url.Parse(webhook); err != nil || u.Scheme != "https" || u.Host == "" {
		webhookErr = errors.New("secrets.alertmanagerWebhook: does not hold an https URL")
	}
	r.secrets = resolvedSecrets{dnsToken: dns, alertmanagerWebhook: webhook}
	var pullErr error
	if r.cfg.Distribution == clusterconfig.DistributionK3s && r.cfg.Secrets.RegistryPullToken != "" {
		token, err := resolver.Resolve(ctx, r.cfg.Secrets.RegistryPullToken)
		token = strings.TrimSpace(token)
		switch {
		case err != nil:
			pullErr = fmt.Errorf("secrets.registryPullToken: %w", err)
		case !pullTokenForm.MatchString(token):
			pullErr = errors.New("secrets.registryPullToken: must hold one token and nothing else")
		}
		r.secrets.registryPullToken = token
	}
	return "the secrets resolve", errors.Join(dnsErr, webhookErr, pullErr)
}

func (r *run) guardPreflight(ctx context.Context) (string, error) {
	var failed []string
	for _, c := range r.deps.Preflight(ctx) {
		if c.Status == preflight.StatusFail {
			failed = append(failed, c.Name+": "+c.Detail)
		}
	}
	if len(failed) > 0 {
		return "", errors.New(strings.Join(failed, "; "))
	}
	return "preflight passed", nil
}

// guardValues refuses a values directory that lacks a registered cluster:
// what join renders from it would cut that cluster off (ADR-0147 section 4).
func (r *run) guardValues(ctx context.Context) (string, error) {
	registered, err := r.deps.ListClusters(ctx)
	if err != nil {
		return "", fmt.Errorf("list the registered clusters: %w", err)
	}
	r.plan, err = clustervalues.PlanJoin(r.cfg, registered, r.opts.DefaultRunsWorkloads)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("holds the %d other cluster(s)", len(r.plan.Inventory.Clusters)-1), nil
}

type hostPort struct {
	host string
	port int
}

func (r *run) guardEndpoints(context.Context) (string, error) {
	var platformErr, targetErr error
	r.platform, r.platformAPI, platformErr = connect("the Platform", r.deps.Platform)
	r.target, r.targetAPI, targetErr = connect("the cluster", r.deps.Target)
	return fmt.Sprintf("apiservers %s:%d (Platform) and %s:%d", r.platformAPI.host, r.platformAPI.port,
		r.targetAPI.host, r.targetAPI.port), errors.Join(platformErr, targetErr)
}

func connect(what string, open func() (Cluster, error)) (Cluster, hostPort, error) {
	cluster, err := open()
	if err != nil {
		return nil, hostPort{}, fmt.Errorf("connect to %s: %w", what, err)
	}
	u, err := url.Parse(cluster.Endpoint())
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, hostPort{}, fmt.Errorf("the apiserver of %s, %q, must be an https URL", what, cluster.Endpoint())
	}
	port := 443
	if raw := u.Port(); raw != "" {
		if port, err = strconv.Atoi(raw); err != nil {
			return nil, hostPort{}, fmt.Errorf("the apiserver of %s has port %q: %w", what, raw, err)
		}
	}
	return cluster, hostPort{host: u.Hostname(), port: port}, nil
}

func (r *run) guardTenantNATS(ctx context.Context) (string, error) {
	if r.plan.Inventory.Clusters == nil {
		return "", errors.New("not checked: the values directory is not ready")
	}
	if r.plan.Inventory.Platform.NATS == nil {
		return "the Platform serves the Tenant NATS", nil
	}
	// planPlatform has refused a config file without the nats the Platform's file has.
	return r.guardNATS(ctx, r.cfg.Platform.NATS.KubeconfigFile, "platform.nats.kubeconfigFile")
}
