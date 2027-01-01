package audit

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029) for Audit
// Log Service's own catalog: DescribeCatalog returns PermissionSpecs, guarded by
// the caller's platform status claims (ADR-0049): only IAM itself - calling as a
// trusted system service via InitializeServiceCatalog - or a human Operator may
// call it. No IAM lookup is involved.
//
// Audit Log Service has no per-project state to provision when a project
// enables it, so it does not implement OnProjectServiceEnabled:
// UnimplementedServiceOperatorServiceHandler answers that one with
// CodeUnimplemented.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	archive archiveDisabler
	runs    ArchiveLock
}

// archiveDisabler is the subset of *auditrepo.RetentionPolicyRepository
// OnProjectDeleted needs.
type archiveDisabler interface {
	DisableArchive(ctx context.Context, projectID string) error
}

// NewServiceOperatorServer wires a ServiceOperatorServer. archive and runs are
// required by OnProjectDeleted; DescribeCatalog never touches them. runs is the
// same per-project lock the archive Job holds while it runs, which is how a run
// in flight is told apart from a crashed one's leftover row.
func NewServiceOperatorServer(archive archiveDisabler, runs ArchiveLock) *ServiceOperatorServer {
	return &ServiceOperatorServer{archive: archive, runs: runs}
}

// OnProjectDeleted stops archiving for the project (ADR-0074 追記(b)): it turns
// archive_enabled off so the archive job stops writing to a Bucket that Storage
// is about to delete. The events themselves are NOT deleted - they age out with
// their retention class. Only a trusted system service (Project Service's
// cascade driver) may call it.
//
// A run already in flight is not interrupted; the answer is IN_PROGRESS until it
// ends, and the driver polls. A job that starts afterwards reads the policy under
// the project lock (Archiver.ArchiveProject) and finds archive off. Archive is
// turned off first, so no run can begin between looking for one and disabling.
//
// Idempotent, so the driver's retry doubles as its poll. A failed write or probe
// is answered as STATUS_FAILED with the reason rather than an RPC error, so the
// driver records it and retries with backoff (mirrors IAM's and Notification's
// OnProjectDeleted).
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
		return nil, connect.NewError(connect.CodeInvalidArgument, "audit: on project deleted: project_id must not be empty")
	}
	if err := s.archive.DisableArchive(ctx, projectID); err != nil {
		return onProjectDeletedFailed(err), nil
	}
	release, free, err := s.runs.TryLock(ctx, projectID)
	if err != nil {
		return onProjectDeletedFailed(err), nil
	}
	if !free {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS,
			Reason: "an archive run for the project is in progress",
		}, nil
	}
	release()
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, nil
}

func onProjectDeletedFailed(err error) *serviceoperatorv1.OnProjectDeletedResponse {
	return &serviceoperatorv1.OnProjectDeletedResponse{
		Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED,
		Reason: err.Error(),
	}
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration, returned by
// DescribeCatalog.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Tamper-evident audit log of platform activity",
	GrantableRoles: []string{storageBucketReaderRole, storageDataWriterRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "storage", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
	},
	HandlesProjectDeletion: true,
}
