package join

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/netip"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Removing takes back what a join gave the Platform and the other clusters,
// for a cluster that never took a Project, such as one whose first join failed
// (ADR-0147). It does not touch the cluster itself, which may be gone, so it
// takes no config file of it: only the values directory and the Platform, and
// the config files of the others where their orchestrators change.

const projectAdmin = "project-admin"

// RemovalIAM is what Remove asks IAM Admin. The Go SDK's platform admin client
// is one.
type RemovalIAM interface {
	WhoAmI(ctx context.Context) (*iamv1.WhoAmIResponse, error)
	ListInternalServiceAccounts(ctx context.Context) iter.Seq2[*iamv1.ServiceAccount, error]
	RevokeTrustedSystemService(ctx context.Context, serviceAccountID string) error
	LeaveServiceGroup(ctx context.Context, serviceAccountID, service string) error
}

// RemoveDeps are the ways to look at and to change the world.
type RemoveDeps struct {
	ListClusters  func(ctx context.Context) ([]*projectv1.ClusterInfo, error)
	RemoveCluster func(ctx context.Context, clusterID string) error
	Platform      func() (Cluster, error)
	// AwaitConnections, Connect, Run and Output are those of Deps.
	AwaitConnections func(ctx context.Context, services []verify.Service, want map[string]string) error
	Connect          func(kubeconfig string) (Cluster, error)
	Run              func(ctx context.Context, command Command) error
	Output           func(ctx context.Context, command Command) ([]byte, error)
	IAM              func(ctx context.Context) (RemovalIAM, io.Closer, error)
	// Log is told the progress.
	Log io.Writer
}

// RemoveOptions say which cluster to remove, and from what.
type RemoveOptions struct {
	ID, ValuesDir, PlatformKubeconfig string
	// RepoDir and AudiencePrefix are those of Options.
	RepoDir, AudiencePrefix string
	// ReservedIDs is that of Options.
	ReservedIDs []string
	// Connected is that of Options: needed for every other joined cluster when
	// the one that goes has public addresses, and refused when it has none.
	Connected []clusterconfig.Connected
	// NATSKubeconfig is of the dedicated Tenant NATS cluster, needed where
	// there is one and the cluster that goes has public addresses.
	NATSKubeconfig string
	// PollInterval and WaitTimeout are those of Options. 0 takes the default.
	PollInterval, WaitTimeout time.Duration
}

// RemoveResult is the outcome of one removal: the guards, then the steps.
type RemoveResult struct {
	Checks preflight.Report
}

// Err is nil only when the cluster is removed.
func (r RemoveResult) Err() error {
	var failed, skipped []string
	for _, c := range r.Checks {
		switch c.Status {
		case preflight.StatusFail:
			failed = append(failed, c.Name)
		case preflight.StatusSkip:
			skipped = append(skipped, c.Name)
		}
	}
	switch {
	case len(failed) > 0:
		return fmt.Errorf("remove: failed: %s", strings.Join(failed, ", "))
	case len(skipped) > 0:
		return fmt.Errorf("remove: incomplete: %s", strings.Join(skipped, ", "))
	}
	return nil
}

// remover is a run of join's with the cluster taken out of its plan.
type remover struct {
	natsKubeconfig string
	*run
	removal RemoveDeps
	// wiring is the Platform without the cluster, once project-admin has it.
	wiring clustervalues.PlatformWiring
	// checkedAddresses says that guard.registration has read which addresses
	// go.
	checkedAddresses bool
}

// guardRemainingClusters wants the config file of each other joined cluster
// when addresses go, as a join does, and none otherwise.
func (r *remover) guardRemainingClusters(ctx context.Context) (string, error) {
	if !r.checkedAddresses {
		return "", errors.New("not checked: the cluster's addresses are not known")
	}
	if len(r.lifted) > 0 {
		return r.guardConnectedClusters(ctx)
	}
	if len(r.opts.Connected) > 0 {
		var ids []string
		for _, c := range r.opts.Connected {
			ids = append(ids, c.ID)
		}
		return "", fmt.Errorf("cluster %s has no public address, so no orchestrator changes: leave out the "+
			"--connected-config of %s", r.cfg.ID, strings.Join(ids, ", "))
	}
	return "no public address goes, so none is needed", nil
}

// guardUnlimited checks that applying each other orchestrator without the
// limits on the cluster's addresses would change nothing else.
func (r *remover) guardUnlimited(ctx context.Context) (string, error) {
	if !r.checkedAddresses {
		return "", errors.New("not checked: the cluster's addresses are not known")
	}
	if len(r.lifted) == 0 {
		return "no orchestrator changes", nil
	}
	if !r.connectedChecked {
		return "", errors.New("not checked: the other joined clusters could not be read")
	}
	return r.checkOrchestrators(ctx, nil)
}

// guardNATSWithout checks the NetworkPolicy of a dedicated NATS cluster
// without the cluster's addresses.
func (r *remover) guardNATSWithout(ctx context.Context) (string, error) {
	if !r.checkedAddresses {
		return "", errors.New("not checked: the cluster's addresses are not known")
	}
	if len(r.lifted) == 0 {
		return "the NetworkPolicy of the Tenant NATS does not change", nil
	}
	if r.plan.Inventory.Platform.NATS == nil {
		return "the Platform serves the Tenant NATS", nil
	}
	return r.guardNATS(ctx, r.natsKubeconfig, "--nats-kubeconfig")
}

func (r *remover) unlimit(ctx context.Context) (string, error) {
	if len(r.orchestrators) == 0 {
		return "no orchestrator changes", nil
	}
	return r.updateOthers(ctx)
}

// Remove removes the cluster. It changes nothing unless every guard passes,
// stops at the first step that fails, and can be run again until it succeeds.
func Remove(ctx context.Context, opts RemoveOptions, deps RemoveDeps) RemoveResult {
	if opts.PollInterval == 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.WaitTimeout == 0 {
		opts.WaitTimeout = defaultWaitTimeout
	}
	r := &remover{removal: deps, run: &run{
		cfg: clusterconfig.Config{ID: opts.ID, ValuesDir: opts.ValuesDir,
			Platform: clusterconfig.Platform{KubeconfigFile: opts.PlatformKubeconfig}},
		opts: Options{RepoDir: opts.RepoDir, AudiencePrefix: opts.AudiencePrefix, ReservedIDs: opts.ReservedIDs, Connected: opts.Connected,
			PollInterval: opts.PollInterval, WaitTimeout: opts.WaitTimeout},
		deps: Deps{ListClusters: deps.ListClusters, AwaitConnections: deps.AwaitConnections, Connect: deps.Connect, Run: deps.Run, Output: deps.Output,
			Log: deps.Log},
		removing: opts.ID,
	}, natsKubeconfig: opts.NATSKubeconfig}
	var checks preflight.Report
	for _, g := range r.removalGuards() {
		checks = append(checks, outcome(g.name)(g.run(ctx)))
	}
	ready := checks.Err() == nil
	for _, s := range r.removalSteps() {
		if !ready {
			checks = append(checks, preflight.Check{Name: s.name, Status: preflight.StatusSkip, Detail: "not run"})
			continue
		}
		r.logf("==> %s: %s", s.name, s.what)
		check := outcome(s.name)(s.run(ctx))
		checks = append(checks, check)
		ready = check.Status == preflight.StatusPass
	}
	return RemoveResult{Checks: checks}
}

func (r *remover) removalGuards() []step {
	return []step{
		{name: "guard.repository", run: r.guardRepository},
		{name: "guard.operator", run: r.guardOperator},
		{name: "guard.registration", run: r.guardRemovable},
		{name: "guard.values", run: r.guardRemainingValues},
		{name: "guard.endpoints", run: r.guardPlatformEndpoint},
		{name: "guard.platform-layers", run: r.guardPlatformLayers},
		{name: "guard.platform-connections", run: r.guardPlatformConnections},
		{name: "guard.connected-clusters", run: r.guardRemainingClusters},
		{name: "guard.orchestrators", run: r.guardUnlimited},
		{name: "guard.tenant-nats", run: r.guardNATSWithout},
	}
}

func (r *remover) removalSteps() []step {
	return []step{
		{projectAdmin, "project-admin lets go of the cluster, which can no longer become ACTIVE", r.releaseCluster},
		{"connections", "take the cluster's connection from the Platform's services", r.disconnect},
		{"unregister", "remove the cluster from the registry", r.unregister},
		{"trusted-services", "revoke the trust in the cluster's ServiceAccounts", r.revokeTrust},
		{"mtls", "delete the cluster's client certificate", r.deleteCertificate},
		// Once nothing of the cluster is left on the Platform, and before the
		// file that has its addresses goes.
		{"existing-clusters", "take the limits on the cluster's addresses out of the other orchestrators", r.unlimit},
		{"tenant-nats", "a dedicated Tenant NATS cluster no longer admits the cluster's nodes", r.applyNATS},
		{"values", "delete what join wrote of the cluster in the values directory", r.deleteValues},
	}
}

// guardOperator wants a human: removing takes authority back, which only one
// may do, and a run that stopped there would leave the rest in place.
func (r *remover) guardOperator(ctx context.Context) (string, error) {
	iam, closer, err := r.removal.IAM(ctx)
	if err != nil {
		return "", fmt.Errorf("connect to IAM Admin: %w", err)
	}
	defer r.close(closer)
	caller, err := iam.WhoAmI(ctx)
	if err != nil {
		return "", fmt.Errorf("a human Operator must run this: ask IAM Admin who the caller is: %w", err)
	}
	if !caller.GetIsOperator() {
		return "", errors.New("a human Operator must run this")
	}
	return "run by a human Operator", nil
}

// guardRemovable lets through a cluster that never took a Project: one that is
// STANDBY, which nothing returns to, or one that was never registered but that
// the values directory has.
func (r *remover) guardRemovable(ctx context.Context) (string, error) {
	id := r.cfg.ID
	if id == clustervalues.BundledClusterID {
		return "", fmt.Errorf("cluster %q is the Platform's own", id)
	}
	registered, err := r.removal.ListClusters(ctx)
	if err != nil {
		return "", fmt.Errorf("list the registered clusters: %w", err)
	}
	var row *projectv1.ClusterInfo
	for _, c := range registered {
		if c.GetClusterId() == id {
			row = c
		}
	}
	connection, recorded, err := clustervalues.FindConnection(r.cfg.ValuesDir, id)
	if err != nil {
		return "", err
	}
	switch {
	case row == nil && !recorded:
		return "", fmt.Errorf("there is nothing of cluster %s to remove: it is not registered, and the values directory "+
			"has no connection of it", id)
	case row != nil && row.GetState() != "STANDBY":
		return "", fmt.Errorf("cluster %s is %s: only a STANDBY cluster, which never took a Project, can be removed", id, row.GetState())
	case row.GetReservedUnits() > 0:
		return "", fmt.Errorf("cluster %s holds %d reserved unit(s)", id, row.GetReservedUnits())
	}
	// join writes the file before it registers, so a row without one means
	// another values directory, and unknown addresses to unlimit.
	if !recorded {
		return "", fmt.Errorf("cluster %s is registered, but the values directory has no %s/connection.yaml: "+
			"give the values directory it was joined with, or write the file with clusters record-connection", id, id)
	}
	for _, raw := range connection.PublicAddresses.List {
		// FindConnection has validated every address.
		address := netip.MustParseAddr(raw)
		r.lifted = append(r.lifted, netip.PrefixFrom(address, address.BitLen()))
	}
	r.checkedAddresses = true
	if row == nil {
		return "not registered, and the values directory has it", nil
	}
	return "STANDBY with nothing reserved", nil
}

// guardRemainingValues requires the connection of every other registered
// cluster, since the Platform is rendered from them, and plans without this
// one.
func (r *remover) guardRemainingValues(ctx context.Context) (string, error) {
	registered, err := r.removal.ListClusters(ctx)
	if err != nil {
		return "", fmt.Errorf("list the registered clusters: %w", err)
	}
	others := slices.DeleteFunc(slices.Clone(registered), r.isRemoved)
	inventory, err := clustervalues.LoadInventory(r.cfg.ValuesDir, others, "")
	if err != nil {
		return "", err
	}
	r.plan = clustervalues.JoinPlan{Inventory: inventory, Registered: others}
	r.cfg.Platform.Domain = inventory.Platform.Domain
	return fmt.Sprintf("holds the %d other cluster(s)", len(inventory.Clusters)), nil
}

func (r *remover) guardPlatformEndpoint(context.Context) (string, error) {
	platform, api, err := connect("the Platform", r.removal.Platform)
	r.platform, r.platformAPI = platform, api
	return fmt.Sprintf("apiserver %s:%d", api.host, api.port), err
}

// releaseCluster applies project-admin alone with the list that lacks the
// cluster. It activates no cluster outside its list, so from here no service
// can lose a cluster that takes Projects.
func (r *remover) releaseCluster(ctx context.Context) (string, error) {
	releases, kube, err := r.platformReleases()
	if err != nil {
		return "", err
	}
	if r.wiring, err = r.renderWithout(ctx, kube); err != nil {
		return "", err
	}
	if err := clustervalues.WritePlatformGenerated(r.cfg.ValuesDir, r.wiring.Files); err != nil {
		return "", err
	}
	first := only(releases, true)
	if err := r.applyPlatformReleases(ctx, first); err != nil {
		return "", err
	}
	if err := r.awaitRollout(ctx, first, r.wiring); err != nil {
		return "", err
	}
	return "project-admin runs without it in its list", nil
}

// only keeps project-admin, or every other release.
func only(releases []platformRelease, admin bool) []platformRelease {
	return slices.DeleteFunc(slices.Clone(releases), func(p platformRelease) bool {
		return (p.name == projectAdmin) != admin
	})
}

func (r *remover) renderWithout(ctx context.Context, kube []string) (clustervalues.PlatformWiring, error) {
	var platformCA string
	if r.defaultRunsWorkloads() {
		var err error
		if platformCA, err = r.platformRootCA(ctx); err != nil {
			return clustervalues.PlatformWiring{}, err
		}
	}
	return clustervalues.RenderPlatform(clustervalues.PlatformInput{
		Inventory: r.plan.Inventory, Registered: r.plan.Registered,
		AudiencePrefix: r.opts.AudiencePrefix, ReservedIDs: r.opts.ReservedIDs, KubeReleases: kube, PlatformCA: platformCA,
	})
}

// disconnect gives the other releases what no longer has the cluster, and
// looks that no Secret kept it.
func (r *remover) disconnect(ctx context.Context) (string, error) {
	releases, kube, err := r.platformReleases()
	if err != nil {
		return "", err
	}
	if err := r.deliverConnections(ctx, releases, kube, r.wiring); err != nil {
		return "", err
	}
	if err := r.secretsLack(ctx, releases, kube, r.cfg.ID+".kubeconfig"); err != nil {
		return "", err
	}
	if err := r.applyPlatformReleases(ctx, only(releases, false)); err != nil {
		return "", err
	}
	if err := r.awaitRollout(ctx, releases, r.wiring); err != nil {
		return "", err
	}
	return fmt.Sprintf("the %d releases run without its connection", len(releases)), nil
}

// secretsLack fails for a key that survived server-side apply, which removes
// only what no other manager applied.
func (r *remover) secretsLack(ctx context.Context, releases []platformRelease, kube []string, name string) error {
	var problems []error
	for _, release := range releases {
		if !slices.Contains(kube, release.name) {
			continue
		}
		live, err := r.platform.Get(ctx, "v1", "Secret", release.namespace, clustervalues.KubeClustersSecret)
		if err != nil {
			return fmt.Errorf("read Secret %s/%s: %w", release.namespace, clustervalues.KubeClustersSecret, err)
		}
		if data, _, _ := unstructured.NestedStringMap(live.Object, "data"); data[name] != "" {
			problems = append(problems, fmt.Errorf("secret %s/%s still has %s, which something else manages too: "+
				"remove that key and run again", release.namespace, clustervalues.KubeClustersSecret, name))
		}
	}
	return errors.Join(problems...)
}

// unregister removes the row, if there is one, and reads the registry until it
// lacks the cluster and holds every other one as before.
func (r *remover) unregister(ctx context.Context) (string, error) {
	registered, err := r.removal.ListClusters(ctx)
	if err != nil {
		return "", fmt.Errorf("list the registered clusters: %w", err)
	}
	found := slices.ContainsFunc(registered, r.isRemoved)
	if found {
		if err := r.removal.RemoveCluster(ctx, r.cfg.ID); err != nil {
			return "", fmt.Errorf("remove the cluster from the registry: %w", err)
		}
	}
	if err := r.retry(ctx, r.confirmRemoval); err != nil {
		return "", err
	}
	if !found {
		return "it was not registered", nil
	}
	return "no longer registered", nil
}

func (r *remover) isRemoved(c *projectv1.ClusterInfo) bool { return c.GetClusterId() == r.cfg.ID }

func (r *remover) confirmRemoval(ctx context.Context) error {
	registered, err := r.removal.ListClusters(ctx)
	if err != nil {
		return fmt.Errorf("list the registered clusters: %w", err)
	}
	if slices.ContainsFunc(registered, r.isRemoved) {
		return fmt.Errorf("%s is registered again: does a values layer set project-admin's clusters over the "+
			"generated one?", r.cfg.ID)
	}
	var problems []error
	for _, before := range r.plan.Registered {
		if !slices.ContainsFunc(registered, func(c *projectv1.ClusterInfo) bool {
			return c.GetClusterId() == before.GetClusterId() && connectionFields(c) == connectionFields(before)
		}) {
			problems = append(problems, fmt.Errorf("the registration of cluster %s changed", before.GetClusterId()))
		}
	}
	return errors.Join(problems...)
}

// revokeTrust takes the authority back from the accounts join made for the
// cluster. The accounts themselves stay: IAM Admin cannot delete one.
func (r *remover) revokeTrust(ctx context.Context) (string, error) {
	iam, closer, err := r.removal.IAM(ctx)
	if err != nil {
		return "", fmt.Errorf("connect to IAM Admin: %w", err)
	}
	defer r.close(closer)

	names := map[string]bool{}
	for _, account := range trustedAccounts {
		names[account.name(r.cfg.ID)] = true
	}
	cacheSync := cacheSyncAccountName(r.cfg.ID)
	var revoked []string
	for account, err := range iam.ListInternalServiceAccounts(ctx) {
		if err != nil {
			return "", fmt.Errorf("list the ServiceAccounts: %w", err)
		}
		// Not trusted, only a member of the registry's group (ADR-0151).
		if account.GetName() == cacheSync {
			if err := iam.LeaveServiceGroup(ctx, account.GetServiceAccountId(), registryService); err != nil {
				return "", fmt.Errorf("take %s out of the %s group: %w", cacheSync, registryService, err)
			}
			revoked = append(revoked, account.GetName())
			continue
		}
		if !names[account.GetName()] {
			continue
		}
		if err := iam.RevokeTrustedSystemService(ctx, account.GetServiceAccountId()); err != nil {
			return "", fmt.Errorf("revoke %s: %w", account.GetName(), err)
		}
		revoked = append(revoked, account.GetName())
	}
	if len(revoked) == 0 {
		return "the cluster has no ServiceAccount", nil
	}
	slices.Sort(revoked)
	return "not trusted: " + strings.Join(revoked, ", ") + " (the accounts themselves stay)", nil
}

// deleteCertificate stops the renewal of the client certificate. One that was
// issued stays valid until it expires.
func (r *remover) deleteCertificate(ctx context.Context) (string, error) {
	own, _, err := r.platformCertificates()
	if err != nil {
		return "", err
	}
	secret, err := certificateSecret(own)
	if err != nil {
		return "", err
	}
	// The Certificate first, or cert-manager writes the Secret again.
	if err := r.platform.Delete(ctx, own.GetAPIVersion(), own.GetKind(), own.GetNamespace(), own.GetName()); err != nil {
		return "", fmt.Errorf("delete Certificate %s/%s: %w", own.GetNamespace(), own.GetName(), err)
	}
	if err := r.platform.Delete(ctx, "v1", "Secret", own.GetNamespace(), secret); err != nil {
		return "", fmt.Errorf("delete Secret %s/%s: %w", own.GetNamespace(), secret, err)
	}
	return "deleted; a copy the cluster holds stays valid until it expires", nil
}

// deleteValues comes last: the connection file is how a run again knows what
// it removes once the row is gone.
func (r *remover) deleteValues(context.Context) (string, error) {
	if err := clustervalues.RemoveJoinFiles(r.cfg.ValuesDir, r.cfg.ID); err != nil {
		return "", err
	}
	return "deleted connection.yaml and generated/; what you wrote in the cluster's directory stays", nil
}
