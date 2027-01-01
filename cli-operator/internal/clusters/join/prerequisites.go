package join

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
)

const (
	// certManagerRepository is where cert-manager's chart is published.
	certManagerRepository = "https://charts.jetstack.io"
	// dnsTokenSecret holds the DNS-01 token. Cloudflare is the one provider
	// supported (ADR-0147).
	dnsTokenSecret = "cloudflare-api-token"
	dnsSolver      = "cloudflare: {apiTokenSecretRef: {name: " + dnsTokenSecret + ", key: api-token}}"

	knativeReleases = "https://github.com/knative/serving/releases/download/"
	// knativeManager owns the settings we change in Knative's ConfigMaps. It
	// differs from fieldManager: under one manager, applying the upstream
	// manifest again would remove our keys.
	knativeManager = "minerva-faas"
	// placeholder stands in a client's Secret until the bootstrap stores the
	// real one, so that the Pods start.
	placeholder = "bootstrap-placeholder"
)

// placeholderSecrets are the Secrets of the clients that the bootstrap
// registers for a workload cluster.
var placeholderSecrets = []struct{ namespace, name string }{
	{"paas-system", "orchestrator-notification-hydra-client"},
	{"build", "build-hydra-client"},
	{"database", "database-admin-hydra-client"},
	{"function", "function-trigger-dispatcher-hydra-client"},
}

// extraNamespaces are those that prerequisites and mtls write to, and the one
// workload-rbac binds in, beyond the releases'.
var extraNamespaces = []string{"cert-manager", "traefik", "monitoring", "iam"}

// prerequisites is what the cluster needs before its helmfile (the production
// counterpart is prereqs_workload of deploy/infra/vultr/wire/prereqs.sh).
func (r *run) prerequisites(ctx context.Context) (string, error) {
	for _, part := range []func(context.Context) error{
		r.namespaces, r.certManager, r.issuers, r.clusterSecrets, r.knative,
	} {
		if err := part(ctx); err != nil {
			return "", err
		}
	}
	// Last, as a DNS-01 challenge is the slowest.
	r.logf("waiting for the tenant wildcard certificate (DNS-01)")
	if err := r.waitCertificate(ctx, r.target, "traefik", "apps-wildcard"); err != nil {
		return "", fmt.Errorf("%w; see `kubectl -n traefik describe certificate apps-wildcard` and the DNS-01 challenge", err)
	}
	return "Namespaces, cert-manager, issuers, the tenant wildcard certificate, Secrets and Knative are in place", nil
}

func (r *run) namespaces(ctx context.Context) error {
	releases, err := r.column(workloadReleases, 2)
	if err != nil {
		return err
	}
	connected, err := r.column(kubeClusterReleases, 1)
	if err != nil {
		return err
	}
	names := slices.Concat(releases, connected, clustervalues.PlatformCANamespaces(), extraNamespaces)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if err := apply(ctx, r.target, fieldManager, namespaceObject(name)); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) certManager(ctx context.Context) error {
	version, err := r.version("CERT_MANAGER_VERSION")
	if err != nil {
		return err
	}
	r.logf("installing cert-manager %s", version)
	err = r.deps.Run(ctx, Command{
		Name: "helm",
		Args: []string{"upgrade", "--install", "cert-manager", "cert-manager", "--repo", certManagerRepository,
			"--version", version, "--namespace", "cert-manager", "--create-namespace",
			"-f", r.repoPath(certManagerValues), "--wait", "--timeout", "300s"},
		Env: map[string]string{"KUBECONFIG": r.cfg.KubeconfigFile},
	})
	if err != nil {
		return fmt.Errorf("install cert-manager: %w", err)
	}
	return nil
}

// issuers applies the DNS-01 token, the two ACME issuers and the tenants'
// wildcard certificate.
func (r *run) issuers(ctx context.Context) error {
	const productionACME = "https://acme-v02.api.letsencrypt.org/directory"
	token := secretObject("cert-manager", dnsTokenSecret, map[string]string{"api-token": strings.TrimSpace(r.secrets.dnsToken)})
	objects := []*unstructured.Unstructured{token}
	for _, t := range []struct {
		file   string
		oldNew []string
	}{
		{wildcardIssuer, []string{"__ACME_EMAIL__", r.cfg.ACME.Email, productionACME, r.cfg.ACME.Server, "__DNS01_SOLVER__", dnsSolver}},
		{customDomainsIssuer, []string{"__ACME_EMAIL__", r.cfg.ACME.Email, productionACME, r.cfg.ACME.Server}},
		{wildcardCertificate, []string{"__APPS_DOMAIN__", r.cfg.ID + ".apps." + r.cfg.Domain}},
	} {
		rendered, err := r.template(t.file, t.oldNew...)
		if err != nil {
			return err
		}
		objects = append(objects, rendered...)
	}
	// cert-manager's webhook may take a moment to answer after the install.
	return r.retry(ctx, func(ctx context.Context) error { return apply(ctx, r.target, fieldManager, objects...) })
}

// clusterSecrets stores where the cluster's own Alertmanager sends (a workload
// cluster has no bridge), and the placeholders of the clients not yet
// registered, never over a Secret that exists.
func (r *run) clusterSecrets(ctx context.Context) error {
	webhook := secretObject("monitoring", "alertmanager-webhook",
		map[string]string{"webhook-url": strings.TrimSpace(r.secrets.alertmanagerWebhook)})
	if err := apply(ctx, r.target, fieldManager, webhook); err != nil {
		return err
	}
	for _, s := range placeholderSecrets {
		if _, err := r.target.Create(ctx, secretObject(s.namespace, s.name, map[string]string{"secret": placeholder})); err != nil {
			return fmt.Errorf("create the placeholder Secret %s/%s: %w", s.namespace, s.name, err)
		}
	}
	return nil
}

// knative installs Knative Serving's core, the FaaS data plane, and our
// settings (ADR-0108), as deploy/cluster/knative/apply.sh does.
func (r *run) knative(ctx context.Context) error {
	version, err := r.version("KNATIVE_VERSION")
	if err != nil {
		return err
	}
	r.logf("installing Knative Serving %s", version)
	crds, err := r.upstream(ctx, knativeReleases+version+"/serving-crds.yaml")
	if err != nil {
		return err
	}
	if err := apply(ctx, r.target, fieldManager, crds...); err != nil {
		return err
	}
	for _, crd := range crds {
		if crd.GetKind() != "CustomResourceDefinition" {
			continue
		}
		err := r.waitReady(ctx, r.target, crd.GetAPIVersion(), crd.GetKind(), "", crd.GetName(),
			func(o *unstructured.Unstructured) bool { return conditionTrue(o, "Established") })
		if err != nil {
			return err
		}
	}
	core, err := r.upstream(ctx, knativeReleases+version+"/serving-core.yaml")
	if err != nil {
		return err
	}
	if err := apply(ctx, r.target, fieldManager, core...); err != nil {
		return err
	}
	for _, name := range []string{"config-features.yaml", "config-autoscaler.yaml", "config-observability.yaml"} {
		settings, err := r.template(knativeSettings + name)
		if err != nil {
			return err
		}
		// Knative's own webhook checks these, and may not answer yet.
		err = r.retry(ctx, func(ctx context.Context) error { return apply(ctx, r.target, knativeManager, settings...) })
		if err != nil {
			return err
		}
	}
	for _, o := range core {
		if o.GetKind() != "Deployment" {
			continue
		}
		if err := r.waitReady(ctx, r.target, "apps/v1", "Deployment", o.GetNamespace(), o.GetName(), rolledOut); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) upstream(ctx context.Context, url string) ([]*unstructured.Unstructured, error) {
	raw, err := r.deps.Fetch(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	objects, err := decodeManifests(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return objects, nil
}
