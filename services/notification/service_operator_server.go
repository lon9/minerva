package notification

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// fanoutRole is the predefined role notification-worker self-grants to its service
// group on every created project (ADR-0098): view-only across the project's IAM
// resources, enough to call the tenant ListRoleBindings/ListGroupMembers RPCs for
// PROJECT-scope fan-out (replacing the former IamPlatformAdminService bypass RPCs).
const fanoutRole = "iam.security.reviewer"

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/ADR-0030)
// for notification-worker: OnProjectServiceEnabled, called by Project
// Service's CreateProject (project_service.go's CoreServiceEnabler, not the
// generic opt-in EnableService RPC - Notification Service is a mandatory,
// non-optional control-plane capability granted to every project at creation
// time, never individually enabled/disabled); and DescribeCatalog, returning
// permissions.go's PermissionSpecs. Notification Service historically
// registered no permission_key of its own (ADR-0054's
// "<service>.notifications.receive" keys were only ever registered by each
// *source* service) - SendNotification makes it a source too
// (source_service "notification"), so it now registers its own key the same
// way any other source service does.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter svcoperator.ServiceGroupRoleGranter
	deleter projectNotificationDeleter
}

// projectNotificationDeleter is the subset of *notificationrepo.EventRepository
// OnProjectDeleted needs.
type projectNotificationDeleter interface {
	DeleteByProjectID(ctx context.Context, projectID string) (int64, error)
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. granter may be nil
// (fan-out not yet configured, mirrors IngestDeps.FanOut's own nil default),
// in which case every OnProjectServiceEnabled call fails explicitly rather than
// the listener not existing at all - a
// notification-worker instance brought up before its IAM credentials are
// wired stays reachable (and diagnosable) on this port instead of making
// Project Service's CreateProject fail with an ambiguous connection error.
// deleter is required: unlike fan-out it needs only the database
// notification-worker cannot start without.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter, deleter projectNotificationDeleter) *ServiceOperatorServer {
	return &ServiceOperatorServer{granter: granter, deleter: deleter}
}

// OnProjectDeleted removes every notification of the project, read or unread
// (ADR-0074 Project deletion cascade). Only a trusted system service (Project
// Service's cascade driver) may call it - an Operator's manual retry goes
// through Project Service's RetryProjectDeletionTask, never straight here.
//
// Idempotent, so the driver's retry doubles as its poll: a repeat call finds
// nothing left and still answers STATUS_DONE. A failed delete is answered as
// STATUS_FAILED with the reason rather than an RPC error, so the driver records
// the reason on the task and retries with backoff (mirrors IAM's
// OnProjectDeleted). The work is a single statement, so IN_PROGRESS is never
// needed.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	projectID := req.GetProjectId()
	if projectID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "notification: on project deleted: project_id must not be empty")
	}
	if _, err := s.deleter.DeleteByProjectID(ctx, projectID); err != nil {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED,
			Reason: err.Error(),
		}, nil
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, nil
}

// OnProjectServiceEnabled grants notification-worker's service group the
// "iam.security.reviewer" RoleBinding on req.Msg.GetProjectId()
// (GrantRoleToServiceGroup resolves the grantee
// from the caller's own token, never from a request field - ADR-0030's
// "対象サービス自身が能動的に取得しに行く" self-granting pattern). Guarded by
// requireTrustedSystemService, mirroring services/project's
// ServiceOperatorServer.DescribeCatalog: only Project Service, authenticated
// as its own trusted ServiceAccount, may trigger this.
//
// Idempotent (ADR-0057): a codes.AlreadyExists from the grant call - IAM's
// GrantRoleToServiceGroup surfacing repo.ErrRoleBindingAlreadyExists -
// is treated as success rather than an error. This RPC's job is "ensure the
// RoleBinding exists", which an already-granted RoleBinding already
// satisfies; the fixed-ID internal Project's bootstrap trigger
// (ProjectPlatformAdminService.EnableCoreServicesForInternalProject) calls
// this same RPC with the same project_id every time it runs, unlike
// CreateProject's own call, which never repeats for a given project_id.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "notification", req.GetProjectId(), fanoutRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns permissions.go's PermissionSpecs (mirrors
// services/project/service_operator_server.go's identically-shaped
// implementation), guarded the same way: only IAM itself (calling as a
// trusted system service via InitializeServiceCatalog) or a human Operator
// may call this.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration, returned by
// DescribeCatalog.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "In-app notifications for platform events",
	GrantableRoles: []string{fanoutRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
	},
	HandlesProjectDeletion: true,
}
