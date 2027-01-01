package admin

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// ErrApplicationNotOwned means the Application does not exist in the
// caller's Project. An Application of another Project is reported exactly
// like a missing one.
var ErrApplicationNotOwned = errors.New("admin: application not found in project")

// ErrFunctionNotOwned means the Function does not exist in the caller's
// Project, reported exactly like a missing one.
var ErrFunctionNotOwned = errors.New("admin: function not found in project")

// ErrJobNotOwned means the Job does not exist in the caller's Project,
// reported exactly like a missing one.
var ErrJobNotOwned = errors.New("admin: job not found in project")

// workloadIdentityBindingService is the subset of
// *workloadidentity.BindingService the Connect handlers need.
type workloadIdentityBindingService interface {
	Create(ctx context.Context, serviceAccountID, subject, clusterID string) (workloadidentity.Binding, error)
	Get(ctx context.Context, id string) (workloadidentity.Binding, error)
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, serviceAccountID string) ([]workloadidentity.Binding, error)
	ListByProject(ctx context.Context, projectID string) ([]workloadidentity.Binding, error)
}

// applicationOwnershipVerifier confirms an Application, or a Job, belongs to a
// Project by asking Application Service. It returns ErrApplicationNotOwned (or
// ErrJobNotOwned) when it does not, and any other error when the answer could
// not be obtained.
type applicationOwnershipVerifier interface {
	VerifyApplicationOwnership(ctx context.Context, projectID, environmentID, applicationID string) (clusterID string, err error)
	VerifyJobOwnership(ctx context.Context, projectID, environmentID, jobID string) (clusterID string, err error)
}

// functionOwnershipVerifier is applicationOwnershipVerifier for Functions: it
// asks Function Service and returns ErrFunctionNotOwned when the Function is
// not the Project's.
type functionOwnershipVerifier interface {
	VerifyFunctionOwnership(ctx context.Context, projectID, environmentID, functionID string) (clusterID string, err error)
}

// WithWorkloadIdentityBindings enables the WorkloadIdentityBinding RPCs
// (ADR-0063). Without it they return Unimplemented, so a deployment that has
// not configured workload identity fails visibly rather than half-working.
// functions may be nil: binding a Function is then Unimplemented.
func WithWorkloadIdentityBindings(bindings workloadIdentityBindingService, applications applicationOwnershipVerifier, functions functionOwnershipVerifier) ServerOption {
	return func(s *Server) {
		s.workloadBindings, s.applicationOwners, s.functionOwners = bindings, applications, functions
	}
}

// idSegment is what an environment or application ID must look like to be
// placed in a subject. It excludes ':' so a caller cannot splice extra
// segments into "system:serviceaccount:<namespace>:<name>".
var idSegment = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// workloadSubject is the "sub" claim Kubernetes puts in the projected token of
// the ServiceAccount the Orchestrator creates for an Application, Function or
// Job: the Environment's Namespace and the workload's ID (ADR-0063).
func workloadSubject(environmentID, workloadID string) (string, error) {
	if !idSegment.MatchString(environmentID) || !idSegment.MatchString(workloadID) {
		return "", connect.NewError(connect.CodeInvalidArgument, "environment_id and the application_id, function_id or job_id must be non-empty lowercase alphanumeric ids")
	}
	return fmt.Sprintf("system:serviceaccount:%s:%s", paasv1beta1.NamespaceName(environmentID), workloadID), nil
}

// workloadTarget resolves which workload a binding request names: exactly one
// of application_id, function_id and job_id. It returns the id for the subject
// and the ownership check that confirms it is the caller's Project's.
func (s *Server) workloadTarget(msg *iamv1.CreateWorkloadIdentityBindingRequest) (id string, verify func(context.Context) (string, error), err error) {
	app, fn, job := msg.GetApplicationId(), msg.GetFunctionId(), msg.GetJobId()
	named := 0
	for _, v := range []string{app, fn, job} {
		if v != "" {
			named++
		}
	}
	switch {
	case named > 1:
		return "", nil, connect.NewError(connect.CodeInvalidArgument, "set exactly one of application_id, function_id and job_id")
	case job != "":
		return job, func(ctx context.Context) (string, error) {
			return s.applicationOwners.VerifyJobOwnership(ctx, msg.GetProjectId(), msg.GetEnvironmentId(), job)
		}, nil
	case fn != "":
		if s.functionOwners == nil {
			return "", nil, connect.NewError(connect.CodeUnimplemented, "function workload identity bindings are not configured")
		}
		return fn, func(ctx context.Context) (string, error) {
			return s.functionOwners.VerifyFunctionOwnership(ctx, msg.GetProjectId(), msg.GetEnvironmentId(), fn)
		}, nil
	default:
		// An empty application_id fails the subject check below as InvalidArgument.
		return app, func(ctx context.Context) (string, error) {
			return s.applicationOwners.VerifyApplicationOwnership(ctx, msg.GetProjectId(), msg.GetEnvironmentId(), app)
		}, nil
	}
}

var errWorkloadIdentityNotConfigured = connect.NewError(connect.CodeUnimplemented, "workload identity bindings are not configured")

func (s *Server) CreateWorkloadIdentityBinding(ctx context.Context, req *iamv1.CreateWorkloadIdentityBindingRequest) (_ *iamv1.WorkloadIdentityBinding, err error) {
	rec := auditRecord{action: auditActionWorkloadIdentityBindingCreate, resourceType: auditResourceWorkloadIdentityBinding, projectID: req.GetProjectId()}
	defer s.settleAudit(ctx, &rec, &err)
	if s.workloadBindings == nil {
		return nil, errWorkloadIdentityNotConfigured
	}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionWorkloadIdentityBindingCreate); err != nil {
		return nil, err
	}
	workloadID, verifyOwnership, err := s.workloadTarget(req)
	if err != nil {
		return nil, err
	}
	subject, err := workloadSubject(req.GetEnvironmentId(), workloadID)
	if err != nil {
		return nil, err
	}
	account, err := s.serviceAccountInProject(ctx, req.GetProjectId(), req.GetServiceAccountId())
	if err != nil {
		return nil, err
	}
	if err := s.requireCallerHoldsServiceAccount(ctx, account.ProjectID, account.ID, "bind a workload to this service account"); err != nil {
		return nil, err
	}
	// The subject is only bound once Application or Function Service confirms
	// the workload is this Project's: otherwise one Project's admin could bind
	// another Project's workload to their own ServiceAccount.
	clusterID, err := verifyOwnership(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// The workload's token is issued by its own cluster, so the binding is
	// keyed by that cluster's issuer (ADR-0097).
	binding, err := s.workloadBindings.Create(ctx, req.GetServiceAccountId(), subject, clusterID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = binding.ID
	return workloadIdentityBindingToProto(binding), nil
}

func (s *Server) ListWorkloadIdentityBindings(ctx context.Context, req *iamv1.ListWorkloadIdentityBindingsRequest) (*iamv1.ListWorkloadIdentityBindingsResponse, error) {
	if s.workloadBindings == nil {
		return nil, errWorkloadIdentityNotConfigured
	}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionWorkloadIdentityBindingRead); err != nil {
		return nil, err
	}
	bindings, err := s.workloadBindingsOf(ctx, req.GetProjectId(), req.GetServiceAccountId())
	if err != nil {
		return nil, err
	}
	out := make([]*iamv1.WorkloadIdentityBinding, len(bindings))
	for i, b := range bindings {
		out[i] = workloadIdentityBindingToProto(b)
	}
	return &iamv1.ListWorkloadIdentityBindingsResponse{Bindings: out}, nil
}

// workloadBindingsOf lists one ServiceAccount's bindings, or the whole
// Project's when none is named. The caller has been authorised for projectID.
func (s *Server) workloadBindingsOf(ctx context.Context, projectID, serviceAccountID string) ([]workloadidentity.Binding, error) {
	list := s.workloadBindings.ListByProject
	id := projectID
	if serviceAccountID != "" {
		if _, err := s.serviceAccountInProject(ctx, projectID, serviceAccountID); err != nil {
			return nil, err
		}
		list, id = s.workloadBindings.List, serviceAccountID
	}
	bindings, err := list(ctx, id)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return bindings, nil
}

func (s *Server) DeleteWorkloadIdentityBinding(ctx context.Context, req *iamv1.DeleteWorkloadIdentityBindingRequest) (_ *iamv1.DeleteWorkloadIdentityBindingResponse, err error) {
	rec := auditRecord{action: auditActionWorkloadIdentityBindingDelete, resourceType: auditResourceWorkloadIdentityBinding, resourceID: req.GetWorkloadIdentityBindingId()}
	defer s.settleAudit(ctx, &rec, &err)
	if s.workloadBindings == nil {
		return nil, errWorkloadIdentityNotConfigured
	}
	binding, err := s.workloadBindings.Get(ctx, req.GetWorkloadIdentityBindingId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// A binding names no Project itself; the Project that owns it is its
	// ServiceAccount's, never anything the caller supplies.
	account, err := s.serviceAccounts.Get(ctx, binding.ServiceAccountID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.projectID = account.ProjectID
	if err := s.requirePermission(ctx, account.ProjectID, PermissionWorkloadIdentityBindingDelete); err != nil {
		return nil, err
	}
	if err := s.workloadBindings.Delete(ctx, binding.ID); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.DeleteWorkloadIdentityBindingResponse{}, nil
}

// serviceAccountInProject returns the ServiceAccount only if it belongs to
// projectID. One of another Project is reported as not found, so a caller
// cannot learn which ServiceAccount ids exist elsewhere.
func (s *Server) serviceAccountInProject(ctx context.Context, projectID, serviceAccountID string) (repo.ServiceAccount, error) {
	account, err := s.serviceAccounts.Get(ctx, serviceAccountID)
	if err != nil {
		return repo.ServiceAccount{}, s.connectError(ctx, err)
	}
	if account.ProjectID != projectID {
		return repo.ServiceAccount{}, s.connectError(ctx, repo.ErrNotFound)
	}
	return account, nil
}

func workloadIdentityBindingToProto(b workloadidentity.Binding) *iamv1.WorkloadIdentityBinding {
	return &iamv1.WorkloadIdentityBinding{WorkloadIdentityBindingId: b.ID, ServiceAccountId: b.ServiceAccountID, Subject: b.Subject}
}
