package application

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

// OrphanBatchSize is the most ids sent per list in one FindMissingResources
// call; Project Service rejects larger lists (ADR-0082).
const OrphanBatchSize = 500

// orphanReportTimeout caps one report run.
const orphanReportTimeout = 2 * time.Minute

// OTelMeterName is the meter the orphan gauge is registered on.
const OTelMeterName = "github.com/lon9/minerva/services/application"

// orphanKinds is the fixed set of reported kinds, so a kind with no orphans
// is exported as 0 rather than disappearing from the series.
var orphanKinds = []string{
	"Environment", "Application", "Build", "Release", "ConfigRevision", "Job",
	"Database", "Function", "KVStore", "Volume", "Workspace", "CustomDomain",
}

// OrphanCounts is the number of CRDs per kind whose Project or Environment is
// missing from (or deleted in) Project Service.
type OrphanCounts map[string]int

// MissingFinder asks Project Service which of the given ids no longer exist.
type MissingFinder interface {
	FindMissingResources(ctx context.Context, projectIDs, environmentIDs []string) (missingProjectIDs, missingEnvironmentIDs []string, err error)
}

// OrphanReporter compares the ids stamped on CRDs with Project Service
// (ADR-0082 Decision 4). It only reports: deleting on a false positive would
// destroy a healthy tenant's resources, so removal stays an operator decision.
type OrphanReporter struct {
	client client.Client
	finder MissingFinder
	// clusters are the workload clusters to visit (ADR-0097); empty means the
	// client's context-free default, the single-cluster setup.
	clusters func() []string
}

// OrphanReporterOption customises an OrphanReporter.
type OrphanReporterOption func(*OrphanReporter)

// WithOrphanClusters makes the report visit each of these workload clusters in
// turn. c must then be a kubeclient.Routed, which sends each list to the
// cluster the context names.
func WithOrphanClusters(clusterIDs func() []string) OrphanReporterOption {
	return func(r *OrphanReporter) { r.clusters = clusterIDs }
}

func NewOrphanReporter(c client.Client, finder MissingFinder, opts ...OrphanReporterOption) *OrphanReporter {
	r := &OrphanReporter{client: c, finder: finder}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// OrphanedResource is one CRD whose Project or Environment Project Service no
// longer has. ProjectMissing and EnvironmentMissing say which owner is gone; at
// least one is true.
type OrphanedResource struct {
	Kind string
	Name string
	// Namespace is empty for the cluster-scoped Environment.
	Namespace string
	// ClusterID is empty in the single-cluster setup.
	ClusterID          string
	ProjectID          string
	EnvironmentID      string
	ProjectMissing     bool
	EnvironmentMissing bool
	CreatedAt          time.Time
}

// OrphanReport is the result of one check: every orphan, ordered by kind, then
// cluster, namespace and name, plus the per-kind totals.
type OrphanReport struct {
	Resources []OrphanedResource
	Counts    OrphanCounts
	// UnreachableClusters names the workload clusters that could not be
	// listed. Their CRDs are not in Resources or Counts, so a report with any
	// is partial. Find returns one only while at least one cluster answered.
	UnreachableClusters []string
}

// resourceRef is one CRD's identity and owning ids. An empty environmentID
// means the resource belongs to its Project alone.
type resourceRef struct {
	kind, name, namespace, clusterID string
	projectID, environmentID         string
	createdAt                        time.Time
}

// Report counts orphaned CRDs. Any failure returns an error rather than
// counts, so an outage is never published as "zero orphans".
func (r *OrphanReporter) Report(ctx context.Context) (OrphanCounts, error) {
	report, err := r.Find(ctx)
	if err != nil {
		return nil, err
	}
	if len(report.UnreachableClusters) > 0 {
		return nil, fmt.Errorf("clusters unreachable: %s", strings.Join(report.UnreachableClusters, ", "))
	}
	return report.Counts, nil
}

// Find lists the orphaned CRDs themselves. A workload cluster that cannot be
// listed is named in UnreachableClusters while the others are still reported;
// when none can be listed, or Project Service fails, it is an error, never an
// empty list that would read as "no orphans".
func (r *OrphanReporter) Find(ctx context.Context) (OrphanReport, error) {
	refs, unreachable, err := r.collectTolerant(ctx)
	if err != nil {
		return OrphanReport{}, err
	}
	projects, envs := distinctIDs(refs)
	missingProjects, missingEnvs, err := r.findMissing(ctx, projects, envs)
	if err != nil {
		return OrphanReport{}, err
	}

	report := OrphanReport{Counts: make(OrphanCounts, len(orphanKinds))}
	for _, kind := range orphanKinds {
		report.Counts[kind] = 0
		var orphans []OrphanedResource
		for _, ref := range refs[kind] {
			projectMissing, envMissing := missingProjects[ref.projectID], missingEnvs[ref.environmentID]
			if !projectMissing && !envMissing {
				continue
			}
			orphans = append(orphans, OrphanedResource{
				Kind: ref.kind, Name: ref.name, Namespace: ref.namespace, ClusterID: ref.clusterID,
				ProjectID: ref.projectID, EnvironmentID: ref.environmentID,
				ProjectMissing: projectMissing, EnvironmentMissing: envMissing, CreatedAt: ref.createdAt,
			})
		}
		sort.Slice(orphans, func(i, j int) bool {
			a, b := orphans[i], orphans[j]
			if a.ClusterID != b.ClusterID {
				return a.ClusterID < b.ClusterID
			}
			if a.Namespace != b.Namespace {
				return a.Namespace < b.Namespace
			}
			return a.Name < b.Name
		})
		report.Counts[kind] = len(orphans)
		report.Resources = append(report.Resources, orphans...)
	}
	report.UnreachableClusters = unreachable
	return report, nil
}

// collectTolerant is collect that skips a cluster it cannot list, returning
// the skipped ids. It fails only when every cluster failed.
func (r *OrphanReporter) collectTolerant(ctx context.Context) (map[string][]resourceRef, []string, error) {
	clusters := r.clusterIDs()
	if len(clusters) == 0 {
		refs := make(map[string][]resourceRef, len(orphanKinds))
		return refs, nil, r.collectInto(ctx, "", refs)
	}
	refs := make(map[string][]resourceRef, len(orphanKinds))
	var unreachable []string
	var lastErr error
	for _, id := range clusters {
		// Collect into a scratch map so a half-listed cluster adds nothing.
		scratch := make(map[string][]resourceRef, len(orphanKinds))
		if err := r.collectInto(kubeclient.WithCluster(ctx, id), id, scratch); err != nil {
			unreachable = append(unreachable, id)
			lastErr = fmt.Errorf("cluster %s: %w", id, err)
			continue
		}
		for kind, list := range scratch {
			refs[kind] = append(refs[kind], list...)
		}
	}
	if len(unreachable) == len(clusters) {
		return nil, nil, lastErr
	}
	return refs, unreachable, nil
}

func (r *OrphanReporter) collectInto(ctx context.Context, clusterID string, refs map[string][]resourceRef) error {
	// Each kind is folded into resourceRefs one page at a time, so the full
	// objects of a large cluster are never held together.
	var envs paasv1beta1.EnvironmentList
	if err := kubeclient.EachPage(ctx, r.client, &envs, kubeclient.DefaultPageSize, func() error {
		for _, e := range envs.Items {
			refs["Environment"] = append(refs["Environment"], resourceRef{
				kind: "Environment", name: e.Name, namespace: e.Namespace, clusterID: clusterID,
				projectID: e.Spec.ProjectID, environmentID: e.Spec.EnvironmentID, createdAt: e.CreationTimestamp.Time,
			})
		}
		return nil
	}); err != nil {
		return fmt.Errorf("application: list environments: %w", err)
	}

	var apps paasv1beta1.ApplicationList
	if err := r.eachLabelled(ctx, "Application", clusterID, refs, &apps, func() (n int, at func(int) metav1.Object) {
		return len(apps.Items), func(i int) metav1.Object { return &apps.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list applications: %w", err)
	}
	var builds paasv1beta1.BuildList
	if err := r.eachLabelled(ctx, "Build", clusterID, refs, &builds, func() (int, func(int) metav1.Object) {
		return len(builds.Items), func(i int) metav1.Object { return &builds.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list builds: %w", err)
	}
	var releases paasv1beta1.ReleaseList
	if err := r.eachLabelled(ctx, "Release", clusterID, refs, &releases, func() (int, func(int) metav1.Object) {
		return len(releases.Items), func(i int) metav1.Object { return &releases.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list releases: %w", err)
	}
	var revisions paasv1beta1.ConfigRevisionList
	if err := r.eachLabelled(ctx, "ConfigRevision", clusterID, refs, &revisions, func() (int, func(int) metav1.Object) {
		return len(revisions.Items), func(i int) metav1.Object { return &revisions.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list config revisions: %w", err)
	}
	var jobs paasv1beta1.JobList
	if err := r.eachLabelled(ctx, "Job", clusterID, refs, &jobs, func() (int, func(int) metav1.Object) {
		return len(jobs.Items), func(i int) metav1.Object { return &jobs.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list jobs: %w", err)
	}
	var databases paasv1beta1.DatabaseList
	if err := r.eachLabelled(ctx, "Database", clusterID, refs, &databases, func() (int, func(int) metav1.Object) {
		return len(databases.Items), func(i int) metav1.Object { return &databases.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list databases: %w", err)
	}
	var functions paasv1beta1.FunctionList
	if err := r.eachLabelled(ctx, "Function", clusterID, refs, &functions, func() (int, func(int) metav1.Object) {
		return len(functions.Items), func(i int) metav1.Object { return &functions.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list functions: %w", err)
	}
	var stores paasv1beta1.KVStoreList
	if err := r.eachLabelled(ctx, "KVStore", clusterID, refs, &stores, func() (int, func(int) metav1.Object) {
		return len(stores.Items), func(i int) metav1.Object { return &stores.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list kv stores: %w", err)
	}
	var volumes paasv1beta1.VolumeList
	if err := r.eachLabelled(ctx, "Volume", clusterID, refs, &volumes, func() (int, func(int) metav1.Object) {
		return len(volumes.Items), func(i int) metav1.Object { return &volumes.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list volumes: %w", err)
	}
	var workspaces paasv1beta1.WorkspaceList
	if err := r.eachLabelled(ctx, "Workspace", clusterID, refs, &workspaces, func() (int, func(int) metav1.Object) {
		return len(workspaces.Items), func(i int) metav1.Object { return &workspaces.Items[i] }
	}); err != nil {
		return fmt.Errorf("application: list workspaces: %w", err)
	}
	// A CustomDomain carries its Project in the spec and its Environment in
	// its Namespace. Buckets are not listed: their objects live on the
	// Platform's apiserver, which this report does not visit.
	var domains paasv1beta1.CustomDomainList
	if err := kubeclient.EachPage(ctx, r.client, &domains, kubeclient.DefaultPageSize, func() error {
		for _, d := range domains.Items {
			environmentID, ok := strings.CutPrefix(d.Namespace, paasv1beta1.NamespaceName(""))
			if !ok {
				environmentID = ""
			}
			refs["CustomDomain"] = appendOwned(refs["CustomDomain"], "CustomDomain", clusterID, &d, d.Spec.ProjectID, environmentID)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("application: list custom domains: %w", err)
	}
	return nil
}

// eachLabelled lists one kind page by page and adds a resourceRef to refs[kind]
// for every item that carries the project and environment labels. page reports
// the current page's size and an accessor for its items.
func (r *OrphanReporter) eachLabelled(ctx context.Context, kind, clusterID string, refs map[string][]resourceRef, list client.ObjectList, page func() (int, func(int) metav1.Object)) error {
	return kubeclient.EachPage(ctx, r.client, list, kubeclient.DefaultPageSize, func() error {
		n, at := page()
		for i := 0; i < n; i++ {
			refs[kind] = appendLabelled(refs[kind], kind, clusterID, at(i))
		}
		return nil
	})
}

func appendLabelled(refs []resourceRef, kind, clusterID string, obj metav1.Object) []resourceRef {
	labels := obj.GetLabels()
	projectID, environmentID := labels[paasv1beta1.LabelProjectID], labels[paasv1beta1.LabelEnvironmentID]
	if projectID == "" || environmentID == "" {
		return refs
	}
	return appendOwned(refs, kind, clusterID, obj, projectID, environmentID)
}

func appendOwned(refs []resourceRef, kind, clusterID string, obj metav1.Object, projectID, environmentID string) []resourceRef {
	return append(refs, resourceRef{
		kind: kind, name: obj.GetName(), namespace: obj.GetNamespace(), clusterID: clusterID,
		projectID: projectID, environmentID: environmentID, createdAt: obj.GetCreationTimestamp().Time,
	})
}

func distinctIDs(refs map[string][]resourceRef) (projects, envs []string) {
	seenP, seenE := map[string]bool{}, map[string]bool{}
	for _, list := range refs {
		for _, ref := range list {
			if ref.projectID != "" && !seenP[ref.projectID] {
				seenP[ref.projectID] = true
				projects = append(projects, ref.projectID)
			}
			if ref.environmentID != "" && !seenE[ref.environmentID] {
				seenE[ref.environmentID] = true
				envs = append(envs, ref.environmentID)
			}
		}
	}
	return projects, envs
}

// findMissing sends the ids in chunks of OrphanBatchSize. Project and
// environment lists are chunked independently and paired by position.
func (r *OrphanReporter) findMissing(ctx context.Context, projects, envs []string) (missingProjects, missingEnvs map[string]bool, err error) {
	missingProjects, missingEnvs = map[string]bool{}, map[string]bool{}
	for len(projects) > 0 || len(envs) > 0 {
		p, e := head(projects), head(envs)
		projects, envs = projects[len(p):], envs[len(e):]
		mp, me, err := r.finder.FindMissingResources(ctx, p, e)
		if err != nil {
			return nil, nil, fmt.Errorf("application: find missing resources: %w", err)
		}
		for _, id := range mp {
			missingProjects[id] = true
		}
		for _, id := range me {
			missingEnvs[id] = true
		}
	}
	return missingProjects, missingEnvs, nil
}

func head(ids []string) []string {
	if len(ids) > OrphanBatchSize {
		return ids[:OrphanBatchSize]
	}
	return ids
}

// clusterIDs reads the clusters to visit now: the list can change while the
// service runs.
func (r *OrphanReporter) clusterIDs() []string {
	if r.clusters == nil {
		return nil
	}
	return r.clusters()
}
