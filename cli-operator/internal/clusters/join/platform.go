package join

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	platformHelmfile = "deploy/helmfile/platform-cluster.yaml.gotmpl"
)

// platformRelease is a release of the Platform that holds the clusters, with
// the ServiceAccount its Deployment is found by.
type platformRelease struct{ name, namespace, serviceAccount string }

// platformReleases are project-admin, iam-admin and the releases that build a
// client per cluster.
func (r *run) platformReleases() (all []platformRelease, kube []string, err error) {
	var columns [3][]string
	for i := range columns {
		if columns[i], err = r.column(kubeClusterReleases, i); err != nil {
			return nil, nil, err
		}
	}
	all = []platformRelease{{"project-admin", "project", "project-admin"}, {"iam-admin", "iam", "iam-admin"}}
	for i, name := range columns[0] {
		all = append(all, platformRelease{name, columns[1][i], columns[2][i]})
	}
	return all, columns[0], nil
}

func (r *run) guardPlatformLayers(context.Context) (string, error) {
	_, kube, err := r.platformReleases()
	if err != nil {
		return "", err
	}
	return "nothing overrides the generated Platform values",
		clustervalues.PlatformLayerConflicts(r.cfg.ValuesDir, kube, r.defaultRunsWorkloads())
}

// defaultRunsWorkloads is false too while guard.values has not made a plan,
// which stops the run anyway.
func (r *run) defaultRunsWorkloads() bool {
	runs := r.plan.Inventory.Platform.DefaultRunsWorkloads
	return runs != nil && *runs
}

// guardPlatformConnections compares what join will render with what the
// Platform's services connect with now. The values directory may be behind
// the installation, such as after a wiring by hand: join must not take away a
// live connection, move it, or change the credential it is made with.
func (r *run) guardPlatformConnections(ctx context.Context) (string, error) {
	if r.platform == nil {
		return "", errors.New("not checked: the Platform's cluster could not be reached")
	}
	if r.plan.Inventory.Clusters == nil {
		return "", errors.New("not checked: the values directory is not ready")
	}
	if r.opts.AudiencePrefix == "" {
		return "", errors.New("the audience prefix is required")
	}
	releases, kube, err := r.platformReleases()
	if err != nil {
		return "", err
	}
	var problems []error
	for _, release := range releases {
		deployment, err := r.deploymentOf(ctx, r.platform, release)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !slices.Contains(kube, release.name) {
			continue
		}
		problems = append(problems, r.sameAudiences(release, deployment), r.keepsConnections(ctx, release))
	}
	if err := errors.Join(problems...); err != nil {
		return "", err
	}
	return fmt.Sprintf("the %d releases are installed, and no live connection changes", len(releases)), nil
}

// deploymentOf finds the one Deployment of a release's ServiceAccount: it is
// not named after the release everywhere.
func (r *run) deploymentOf(ctx context.Context, cluster Cluster, release platformRelease) (*unstructured.Unstructured, error) {
	found, err := deploymentsOf(ctx, cluster, release)
	if err != nil {
		return nil, err
	}
	if len(found) != 1 {
		return nil, fmt.Errorf("%s: %d Deployments of %s run as %s, want one: join updates an installed release",
			release.name, len(found), release.namespace, release.serviceAccount)
	}
	return found[0], nil
}

func deploymentsOf(ctx context.Context, cluster Cluster, release platformRelease) ([]*unstructured.Unstructured, error) {
	list, err := cluster.List(ctx, "apps/v1", "Deployment", release.namespace)
	if err != nil {
		return nil, fmt.Errorf("%s: list Deployments: %w", release.name, err)
	}
	var found []*unstructured.Unstructured
	for _, d := range list {
		if sa, _, _ := unstructured.NestedString(d.Object, "spec", "template", "spec", "serviceAccountName"); sa == release.serviceAccount {
			found = append(found, d)
		}
	}
	return found, nil
}

// sameAudiences refuses a prefix other than the one the clusters joined before
// already trust.
func (r *run) sameAudiences(release platformRelease, deployment *unstructured.Unstructured) error {
	volumes, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "volumes")
	var problems []error
	for _, volume := range volumes {
		fields, ok := volume.(map[string]any)
		if !ok {
			continue
		}
		sources, _, _ := unstructured.NestedSlice(fields, "projected", "sources")
		for _, source := range sources {
			fields, ok := source.(map[string]any)
			if !ok {
				continue
			}
			path, _, _ := unstructured.NestedString(fields, "serviceAccountToken", "path")
			audience, _, _ := unstructured.NestedString(fields, "serviceAccountToken", "audience")
			id, isToken := strings.CutSuffix(path, "/token")
			if _, known := r.plan.Inventory.Clusters[id]; !isToken || !known {
				continue
			}
			if want := r.opts.AudiencePrefix + "-" + id; audience != want {
				problems = append(problems, fmt.Errorf("%s: sends cluster %s the audience %s, and join would send %s: "+
					"give the prefix in use with --audience-prefix", release.name, id, audience, want))
			}
		}
	}
	return errors.Join(problems...)
}

// keepsConnections requires each kubeconfig of a live kube-clusters Secret to
// stay, with its apiserver and its token file.
func (r *run) keepsConnections(ctx context.Context, release platformRelease) error {
	live, err := r.platform.Get(ctx, "v1", "Secret", release.namespace, clustervalues.KubeClustersSecret)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: read Secret %s: %w", release.name, clustervalues.KubeClustersSecret, err)
	}
	data, _, _ := unstructured.NestedStringMap(live.Object, "data")
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(data)) {
		problems = append(problems, r.keepsConnection(release, name, data[name]))
	}
	return errors.Join(problems...)
}

// keepsConnection's errors name the apiserver and the token file only: a
// kubeconfig of another kind may hold a credential.
func (r *run) keepsConnection(release platformRelease, name, encoded string) error {
	id := strings.TrimSuffix(name, ".kubeconfig")
	if r.removing != "" && name == r.removing+".kubeconfig" {
		return nil
	}
	server, tokenFile, planned := r.plannedConnection(id)
	if !planned || id+".kubeconfig" != name {
		return fmt.Errorf("%s: Secret %s has %s, which join would remove: add the cluster to the registry and the values "+
			"directory, or check defaultRunsWorkloads", release.name, clustervalues.KubeClustersSecret, name)
	}
	liveServer, liveTokenFile, err := connectionOf(encoded)
	if err != nil {
		return fmt.Errorf("%s: %s of Secret %s cannot be read", release.name, name, clustervalues.KubeClustersSecret)
	}
	if liveServer != server || liveTokenFile != tokenFile {
		return fmt.Errorf("%s: cluster %s is connected to %s with the token file %q, and join would change it to %s with %q",
			release.name, id, liveServer, liveTokenFile, server, tokenFile)
	}
	return nil
}

func (r *run) plannedConnection(id string) (server, tokenFile string, planned bool) {
	if id == clustervalues.BundledClusterID {
		return clustervalues.InClusterServer, clustervalues.InClusterTokenFile, *r.plan.Inventory.Platform.DefaultRunsWorkloads
	}
	c, ok := r.plan.Inventory.Clusters[id]
	return c.APIServerURL, clustervalues.WorkloadTokenFile(id), ok
}

func connectionOf(encoded string) (server, tokenFile string, err error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", err
	}
	config, err := clientcmd.Load(raw)
	if err != nil {
		return "", "", err
	}
	current := config.Contexts[config.CurrentContext]
	if current == nil || config.Clusters[current.Cluster] == nil || config.AuthInfos[current.AuthInfo] == nil {
		return "", "", errors.New("no current context")
	}
	return config.Clusters[current.Cluster].Server, config.AuthInfos[current.AuthInfo].TokenFile, nil
}

// register records the cluster's connection, gives the Platform's services the
// connections of every cluster, and has project-admin register this one, which
// starts STANDBY.
func (r *run) register(ctx context.Context) (string, error) {
	releases, kube, err := r.platformReleases()
	if err != nil {
		return "", err
	}
	wiring, err := r.writePlatformValues(ctx, kube)
	if err != nil {
		return "", err
	}
	if err := r.deliverConnections(ctx, releases, kube, wiring); err != nil {
		return "", err
	}
	if err := r.applyPlatformReleases(ctx, releases); err != nil {
		return "", err
	}
	if err := r.awaitRollout(ctx, releases, wiring); err != nil {
		return "", err
	}
	return r.confirmRegistration(ctx)
}

// writePlatformValues writes the cluster's connection file and the Platform's
// generated layer.
func (r *run) writePlatformValues(ctx context.Context, kube []string) (clustervalues.PlatformWiring, error) {
	var none clustervalues.PlatformWiring
	ca, err := r.target.CAData()
	if err != nil {
		return none, fmt.Errorf("the CA of the cluster's apiserver: %w", err)
	}
	issuer, err := r.target.Issuer(ctx)
	if err != nil {
		return none, fmt.Errorf("read the cluster's issuer: %w", err)
	}
	var platformCA string
	if r.defaultRunsWorkloads() {
		if platformCA, err = r.platformRootCA(ctx); err != nil {
			return none, err
		}
	}
	connection := r.plan.Inventory.Clusters[r.cfg.ID]
	connection.CAData = ca
	clusters := maps.Clone(r.plan.Inventory.Clusters)
	clusters[r.cfg.ID] = connection
	wiring, err := clustervalues.RenderPlatform(clustervalues.PlatformInput{
		Inventory:  clustervalues.Inventory{Platform: r.plan.Inventory.Platform, Clusters: clusters},
		Registered: r.plan.Registered,
		JoiningID:  r.cfg.ID, JoiningArch: r.cfg.Arch, JoiningIssuer: issuer, Capacity: r.cfg.Capacity,
		AudiencePrefix: r.opts.AudiencePrefix, ReservedIDs: r.opts.ReservedIDs, KubeReleases: kube, PlatformCA: platformCA,
	})
	if err != nil {
		return none, err
	}
	if err := clustervalues.WriteConnection(r.cfg.ValuesDir, r.cfg.ID, connection); err != nil {
		return none, err
	}
	return wiring, clustervalues.WritePlatformGenerated(r.cfg.ValuesDir, wiring.Files)
}

// platformRootCA is what the Platform's Pods trust kubernetes.default.svc by,
// which the cluster publishes in every Namespace. The CA of the operator's
// kubeconfig may be that of a load balancer or a tunnel instead.
func (r *run) platformRootCA(ctx context.Context) (string, error) {
	const name = "kube-root-ca.crt"
	published, err := r.platform.Get(ctx, "v1", "ConfigMap", "iam", name)
	if err != nil {
		return "", fmt.Errorf("read ConfigMap iam/%s: %w", name, err)
	}
	ca, _, _ := unstructured.NestedString(published.Object, "data", clustervalues.ClusterCAKey)
	return ca, nil
}

// deliverConnections applies what the Platform's Pods mount. The fields are
// given as data, since server-side apply cannot remove what was stringData.
func (r *run) deliverConnections(ctx context.Context, releases []platformRelease, kube []string,
	wiring clustervalues.PlatformWiring) error {
	data := map[string]any{}
	for name, content := range wiring.Kubeconfigs {
		data[name] = base64.StdEncoding.EncodeToString([]byte(content))
	}
	for _, release := range releases {
		if !slices.Contains(kube, release.name) {
			continue
		}
		secret := object("v1", "Secret", release.namespace, clustervalues.KubeClustersSecret)
		secret.Object["type"] = "Opaque"
		secret.Object["data"] = maps.Clone(data)
		if err := apply(ctx, r.platform, fieldManager, secret); err != nil {
			return err
		}
	}
	bundle := object("v1", "ConfigMap", "iam", clustervalues.ClusterCAConfigMap)
	bundle.Object["data"] = map[string]any{clustervalues.ClusterCAKey: wiring.CABundle}
	return apply(ctx, r.platform, fieldManager, bundle)
}

// applyPlatformReleases applies the releases that hold the clusters and no
// other: a join must not carry unrelated changes of the values directory or
// the checkout into the Platform. Their `needs` are not selected.
func (r *run) applyPlatformReleases(ctx context.Context, releases []platformRelease) error {
	args := []string{"-f", r.repoPath(platformHelmfile)}
	var charts []string
	for _, release := range releases {
		args = append(args, "-l", "name="+release.name)
		charts = append(charts, release.name)
	}
	if err := r.vendorCharts(ctx, charts); err != nil {
		return err
	}
	r.logf("applying %d releases of the Platform's helmfile", len(releases))
	err := r.deps.Run(ctx, Command{
		Name: "helmfile", Args: append(args, "sync"),
		Env: r.helmfileEnv(r.cfg.Platform.KubeconfigFile, clustervalues.PlatformDir),
	})
	if err != nil {
		return fmt.Errorf("helmfile sync of the Platform: %w", err)
	}
	return nil
}

// awaitRollout waits for every release to finish its rollout, then for the
// services that build a client per cluster to hold the connections just
// delivered. The services read the Secrets and the CA bundle while they run,
// so a change of those alone restarts nothing. project-admin's list is a
// ConfigMap file in its Pod template, which its own release applies, and
// iam-admin's CA bundle has no metric: the registration check that follows
// shows project-admin has the list, and verify checks the CA.
func (r *run) awaitRollout(ctx context.Context, releases []platformRelease, wiring clustervalues.PlatformWiring) error {
	var deployments []*unstructured.Unstructured
	for _, release := range releases {
		deployment, err := r.deploymentOf(ctx, r.platform, release)
		if err != nil {
			return err
		}
		deployments = append(deployments, deployment)
	}
	for _, d := range deployments {
		if err := r.waitReady(ctx, r.platform, "apps/v1", "Deployment", d.GetNamespace(), d.GetName(), rolledOut); err != nil {
			return err
		}
	}
	var services []verify.Service
	for _, release := range releases {
		if release.name != projectAdmin && release.name != "iam-admin" {
			services = append(services, verify.Service{Namespace: release.namespace, ServiceAccount: release.serviceAccount})
		}
	}
	want := wantedConnections(wiring)
	// An empty directory is no list: the services keep the one they had, which
	// there is no way to tell from a connection they have not yet let go of.
	if len(services) == 0 || len(want) == 0 {
		return nil
	}
	return r.awaitLoaded(ctx, services, want)
}

// wantedConnections are the fingerprints of the kubeconfig files the services
// are to hold, by cluster ID.
func wantedConnections(wiring clustervalues.PlatformWiring) map[string]string {
	want := make(map[string]string, len(wiring.Kubeconfigs))
	for name, content := range wiring.Kubeconfigs {
		if id, ok := strings.CutSuffix(name, ".kubeconfig"); ok {
			want[id] = verify.Fingerprint(content)
		}
	}
	return want
}

// awaitLoaded polls Deps.AwaitConnections until it passes or the wait ends.
// The files reach the Pods after the kubelet's sync, and the services read the
// directory every 30 seconds, so a first try rarely passes.
func (r *run) awaitLoaded(ctx context.Context, services []verify.Service, want map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, r.opts.WaitTimeout)
	defer cancel()
	ticker := time.NewTicker(r.opts.PollInterval)
	defer ticker.Stop()
	r.logf("waiting for %d services to hold the connections of %d clusters", len(services), len(want))
	var last error
	for {
		err := r.deps.AwaitConnections(ctx, services, want)
		if err == nil {
			return nil
		}
		if ctx.Err() == nil {
			last = err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the services do not hold the connections after %s: %w", r.opts.WaitTimeout, last)
		case <-ticker.C:
		}
	}
}

// confirmRegistration reads the registry until it holds the cluster as join
// rendered it, and every other cluster as before.
func (r *run) confirmRegistration(ctx context.Context) (string, error) {
	var state string
	err := r.retry(ctx, func(ctx context.Context) error {
		registered, err := r.deps.ListClusters(ctx)
		if err != nil {
			return fmt.Errorf("list the registered clusters: %w", err)
		}
		state, err = r.checkRegistered(registered)
		return err
	})
	if err != nil {
		return "", err
	}
	return "registered, state " + state, nil
}

func (r *run) checkRegistered(registered []*projectv1.ClusterInfo) (string, error) {
	now := map[string]*projectv1.ClusterInfo{}
	for _, c := range registered {
		now[c.GetClusterId()] = c
	}
	var problems []error
	for _, before := range r.plan.Registered {
		id := before.GetClusterId()
		if after, ok := now[id]; id != r.cfg.ID && (!ok || connectionFields(after) != connectionFields(before)) {
			problems = append(problems, fmt.Errorf("the registration of cluster %s changed", id))
		}
	}
	joined, ok := now[r.cfg.ID]
	switch {
	case !ok:
		problems = append(problems, fmt.Errorf("%s is not registered: does a values layer set project-admin's clusters over "+
			"the generated one? See project-admin's log", r.cfg.ID))
	case joined.GetApiServerUrl() != r.cfg.APIServerURL || joined.GetArch() != r.cfg.Arch:
		problems = append(problems, fmt.Errorf("%s is registered with %s (%s), not %s (%s)", r.cfg.ID,
			joined.GetApiServerUrl(), joined.GetArch(), r.cfg.APIServerURL, r.cfg.Arch))
	}
	if err := errors.Join(problems...); err != nil {
		return "", err
	}
	return joined.GetState(), nil
}

func connectionFields(c *projectv1.ClusterInfo) [4]string {
	return [4]string{c.GetArch(), c.GetApiServerUrl(), c.GetOidcIssuer(), c.GetJwksUrl()}
}

// apiServerAddress is the host and port of the URL the Platform reaches the
// cluster at.
func apiServerAddress(raw string) (hostPort, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return hostPort{}, fmt.Errorf("apiServerURL %q has no host", raw)
	}
	port := 443
	if text := u.Port(); text != "" {
		if port, err = strconv.Atoi(text); err != nil {
			return hostPort{}, fmt.Errorf("apiServerURL %q: %w", raw, err)
		}
	}
	return hostPort{host: u.Hostname(), port: port}, nil
}
