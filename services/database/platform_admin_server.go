package database

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/usagesource"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/proto/paas/database/v1/databasev1connect"
)

// AcrossProjectsLister lists Databases of every Project on every workload cluster, for the
// Operator's capacity and abuse review. It reads each page from scratch (list everything, sort,
// cut): the Operator surface is rarely used, so a stable order matters more than a cursor into
// the apiservers.
type AcrossProjectsLister struct {
	client client.Client
	// clusters are the workload clusters to visit; empty means the client's context-free
	// default, the single-cluster setup.
	clusters func() []string
}

// NewAcrossProjectsLister wires a lister. With cluster ids, c must be a kubeclient.Routed.
func NewAcrossProjectsLister(c client.Client, clusterIDs func() []string) *AcrossProjectsLister {
	return &AcrossProjectsLister{client: c, clusters: clusterIDs}
}

// ListAcrossProjects returns one page of Databases ordered by cluster, Namespace and name,
// optionally only the project's. Clusters are listed in parallel (bounded, each under its own timeout). A cluster that cannot be listed fails the call: a silently
// shorter list would hide exactly the Databases a review is looking for.
func (l *AcrossProjectsLister) ListAcrossProjects(ctx context.Context, projectID string, pageSize int, pageToken string) ([]Summary, string, error) {
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	all, err := l.listAll(ctx, projectID)
	if err != nil {
		return nil, "", err
	}
	sort.Slice(all, func(i, j int) bool { return summaryKey(all[i]) < summaryKey(all[j]) })
	start := sort.Search(len(all), func(i int) bool { return summaryKey(all[i]) > after })
	all = all[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(all) <= limit {
		return all, "", nil
	}
	return all[:limit], pagetoken.EncodeName(summaryKey(all[limit-1])), nil
}

func (l *AcrossProjectsLister) listAll(ctx context.Context, projectID string) ([]Summary, error) {
	var opts []client.ListOption
	if projectID != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID})
	}
	var clusters []string
	if l.clusters != nil {
		clusters = l.clusters()
	}
	if len(clusters) == 0 {
		clusters = []string{""}
	}
	perCluster := make(map[string][]Summary, len(clusters))
	var mu sync.Mutex
	results := usagesource.ForEachCluster(ctx, clusters, clusterReadTimeout, 0, func(ctx context.Context, id string) error {
		clusterCtx := ctx
		if id != "" {
			clusterCtx = kubeclient.WithCluster(ctx, id)
		}
		var list paasv1beta1.DatabaseList
		if err := l.client.List(clusterCtx, &list, opts...); err != nil {
			return fmt.Errorf("list databases: %w", err)
		}
		items := make([]Summary, len(list.Items))
		for i := range list.Items {
			items[i] = Summary{ClusterID: id, Database: list.Items[i]}
		}
		mu.Lock()
		perCluster[id] = items
		mu.Unlock()
		return nil
	})
	var all []Summary
	for _, r := range results {
		if r.Err != nil {
			return nil, fmt.Errorf("cluster %s: %w", r.ClusterID, r.Err)
		}
		all = append(all, perCluster[r.ClusterID]...)
	}
	return all, nil
}

func summaryKey(s Summary) string {
	return s.ClusterID + "/" + s.Database.Namespace + "/" + s.Database.Name
}

// databaseLister is the subset of *AcrossProjectsLister PlatformAdminServer needs.
type databaseLister interface {
	ListAcrossProjects(ctx context.Context, projectID string, pageSize int, pageToken string) ([]Summary, string, error)
}

// forceStopper is the subset of *Service ForceStopDatabase needs.
type forceStopper interface {
	ForceStopDatabase(ctx context.Context, projectID, environmentID, databaseID, reason string) (*paasv1beta1.Database, error)
}

// PlatformAdminServer implements the Operator-or-trusted-system-service DatabasePlatformAdminService on
// database-admin's internal listener. It is guarded by the is_operator claim alone (ADR-0023);
// it is a separate service from the tenant DatabaseService so that only Operators reach it.
type PlatformAdminServer struct {
	databasev1connect.UnimplementedDatabasePlatformAdminServiceHandler
	lister  databaseLister
	stopper forceStopper
	audit   auditlog.Recorder
	logger  *slog.Logger
}

var _ databasev1connect.DatabasePlatformAdminServiceHandler = (*PlatformAdminServer)(nil)

// PlatformAdminOption configures optional PlatformAdminServer collaborators.
type PlatformAdminOption func(*PlatformAdminServer)

// WithPlatformAuditRecorder makes ForceStopDatabase record an event in the owning Project's
// audit log, so a tenant can see that an Operator stopped its Database.
func WithPlatformAuditRecorder(r auditlog.Recorder) PlatformAdminOption {
	return func(s *PlatformAdminServer) {
		if r != nil {
			s.audit = r
		}
	}
}

// NewPlatformAdminServer wires the server.
func NewPlatformAdminServer(lister databaseLister, stopper forceStopper, opts ...PlatformAdminOption) *PlatformAdminServer {
	s := &PlatformAdminServer{lister: lister, stopper: stopper, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *PlatformAdminServer) ListDatabasesAcrossProjects(ctx context.Context, req *databasev1.ListDatabasesAcrossProjectsRequest) (*databasev1.ListDatabasesAcrossProjectsResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	items, next, err := s.lister.ListAcrossProjects(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, connectErrorFor(ctx, s.logger, err)
	}
	out := make([]*databasev1.DatabaseSummary, len(items))
	for i := range items {
		out[i] = summaryToProto(items[i])
	}
	return &databasev1.ListDatabasesAcrossProjectsResponse{Databases: out, NextPageToken: next}, nil
}

// ForceStopDatabase stops the Database exactly as its owner could, but on the say-so of an Operator or a trusted system service (platform automation).
func (s *PlatformAdminServer) ForceStopDatabase(ctx context.Context, req *databasev1.ForceStopDatabaseRequest) (*databasev1.ForceStopDatabaseResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.GetReason())
	if reason == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "reason is required")
	}
	db, err := s.stopper.ForceStopDatabase(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId(), reason)
	if err != nil {
		return nil, connectErrorFor(ctx, s.logger, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionForceStop, db.Name, eventMetadata("environment_id", req.GetEnvironmentId(), "reason", reason))
	return &databasev1.ForceStopDatabaseResponse{}, nil
}
