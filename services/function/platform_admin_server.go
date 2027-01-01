package function

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/usagesource"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
)

// Summary is a Function together with the workload cluster it lives on.
type Summary struct {
	ClusterID string
	Function  paasv1beta1.Function
}

// AcrossProjectsLister lists Functions of every Project on every workload cluster, for the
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

// ListAcrossProjects returns one page of Functions ordered by cluster, Namespace and name,
// optionally only the project's. Clusters are listed in parallel (bounded, each under its own timeout). A cluster that cannot be listed fails the call: a silently
// shorter list would hide exactly the Functions a review is looking for.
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
	results := usagesource.ForEachCluster(ctx, clusters, clusterListTimeout, 0, func(ctx context.Context, id string) error {
		clusterCtx := ctx
		if id != "" {
			clusterCtx = kubeclient.WithCluster(ctx, id)
		}
		var list paasv1beta1.FunctionList
		if err := l.client.List(clusterCtx, &list, opts...); err != nil {
			return fmt.Errorf("list functions: %w", err)
		}
		items := make([]Summary, len(list.Items))
		for i := range list.Items {
			items[i] = Summary{ClusterID: id, Function: list.Items[i]}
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

// clusterListTimeout bounds the list of one workload cluster, so a stuck apiserver fails the
// call instead of holding it open.
const clusterListTimeout = 30 * time.Second

func summaryKey(s Summary) string {
	return s.ClusterID + "/" + s.Function.Namespace + "/" + s.Function.Name
}

// acrossProjectsLister is the subset of *AcrossProjectsLister PlatformAdminServer needs.
type acrossProjectsLister interface {
	ListAcrossProjects(ctx context.Context, projectID string, pageSize int, pageToken string) ([]Summary, string, error)
}

// PlatformAdminServer implements the Operator-or-trusted-system-service FunctionPlatformAdminService on
// function-admin's internal listener. It is guarded by the is_operator claim (or a trusted
// system service), never CheckPermission (ADR-0023); it is separate from the tenant
// FunctionService so that only Operators reach it.
type PlatformAdminServer struct {
	functionv1connect.UnimplementedFunctionPlatformAdminServiceHandler
	lister acrossProjectsLister
	logger *slog.Logger
}

var _ functionv1connect.FunctionPlatformAdminServiceHandler = (*PlatformAdminServer)(nil)

func NewPlatformAdminServer(lister acrossProjectsLister) *PlatformAdminServer {
	return &PlatformAdminServer{lister: lister, logger: slog.Default()}
}

func (s *PlatformAdminServer) ListFunctionsAcrossProjects(ctx context.Context, req *functionv1.ListFunctionsAcrossProjectsRequest) (*functionv1.ListFunctionsAcrossProjectsResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	items, next, err := s.lister.ListAcrossProjects(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		if errors.Is(err, ErrInvalidArgument) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
		return nil, connecterr.Internal(ctx, s.logger, "function", err)
	}
	out := make([]*functionv1.FunctionSummary, len(items))
	for i := range items {
		out[i] = summaryToProto(items[i])
	}
	return &functionv1.ListFunctionsAcrossProjectsResponse{Functions: out, NextPageToken: next}, nil
}

func summaryToProto(s Summary) *functionv1.FunctionSummary {
	f := &s.Function
	auth := "IAM"
	if f.Spec.Invocation.Auth == paasv1beta1.FunctionAuthPublic {
		auth = "PUBLIC"
	}
	out := &functionv1.FunctionSummary{
		FunctionId:       f.Name,
		ProjectId:        f.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:    f.Labels[paasv1beta1.LabelEnvironmentID],
		ClusterId:        s.ClusterID,
		Name:             f.Spec.Name,
		Hostname:         f.Status.Hostname,
		InvocationAuth:   auth,
		ActiveVersionRef: f.Spec.ActiveVersionRef,
	}
	if !f.CreationTimestamp.IsZero() {
		out.CreateTime = timestamppb.New(f.CreationTimestamp.Time)
	}
	return out
}
