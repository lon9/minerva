package database

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/proto/paas/database/v1/databasev1connect"
)

// databaseOps is the subset of *Service the Connect handler needs.
type databaseOps interface {
	CreateDatabase(ctx context.Context, in CreateInput) (*paasv1beta1.Database, error)
	GetDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*paasv1beta1.Database, error)
	GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error)
	ListDatabases(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Database, string, error)
	UpdateDatabase(ctx context.Context, in UpdateInput) (*paasv1beta1.Database, error)
	DeleteDatabase(ctx context.Context, projectID, environmentID, databaseID string) error
	StopDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*paasv1beta1.Database, error)
	StartDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*paasv1beta1.Database, error)
	GetConnectionInfo(ctx context.Context, projectID, environmentID, databaseID string) (ConnectionInfo, error)
	ReadDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) (Credentials, error)
	RotateDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) error
	ReferencingConfigRevisions(ctx context.Context, projectID, environmentID, databaseID string) ([]string, error)
	ListBackups(ctx context.Context, projectID, environmentID, databaseID string, pageSize int, pageToken string) ([]Backup, string, error)
	TriggerBackup(ctx context.Context, projectID, environmentID, databaseID string) (Backup, error)
	ListRestorePoints(ctx context.Context, projectID, environmentID, databaseID string) (RestorePoints, error)
	GetUsage(ctx context.Context, projectID, environmentID, databaseID string) (Usage, error)
}

var _ databaseOps = (*Service)(nil)

// Server implements databasev1connect.DatabaseServiceHandler.
type Server struct {
	ops    databaseOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
}

var _ databasev1connect.DatabaseServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent UDS first,
// direct IAM Authz as fallback, ADR-0012).
func NewServer(ops databaseOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID. Authorisation is
// always on the request's project_id, and only afterwards does the service confirm the
// environment belongs to that project, so an unauthorised caller learns nothing about which ids
// exist. Every RPC calls it first.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "database", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateDatabase(ctx context.Context, req *databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCreate); err != nil {
		return nil, err
	}
	restore := restoreInputFromProto(req.GetRestoreFrom())
	if restore != nil {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRestore); err != nil {
			return nil, err
		}
	}
	plan, err := planFromProto(req.GetPlan())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	db, err := s.ops.CreateDatabase(ctx, CreateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(),
		Name: req.GetName(), DisplayName: req.GetDisplayName(), Version: req.GetVersion(), Plan: plan,
		StorageGB: req.GetStorageGb(), HighAvailability: req.GetHighAvailability(),
		DeletionProtection: req.DeletionProtection, RestoreFrom: restore, Labels: req.GetLabels(),
		Extensions: req.GetExtensions(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionCreate, db.Name, databaseEventMetadata(req.GetEnvironmentId(), db))
	if restore != nil {
		recordEvent(ctx, s.audit, req.GetProjectId(), auditActionRestore, db.Name, restoreEventMetadata(req.GetEnvironmentId(), db, restore))
	}
	return databaseToProto(db), nil
}

func (s *Server) GetDatabase(ctx context.Context, req *databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	db, err := s.ops.GetDatabase(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return databaseToProto(db), nil
}

// GetLimits returns the Project's Database limits and how much of each is used.
func (s *Server) GetLimits(ctx context.Context, req *databasev1.GetLimitsRequest) (*databasev1.GetLimitsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	limits, err := s.ops.GetLimits(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*commonv1.ResourceLimit, 0, len(limits))
	for _, l := range limits {
		out = append(out, &commonv1.ResourceLimit{Resource: l.Resource, Limit: int32(l.Limit), Used: int32(l.Used)})
	}
	return &databasev1.GetLimitsResponse{Limits: out}, nil
}

func (s *Server) ListDatabases(ctx context.Context, req *databasev1.ListDatabasesRequest) (*databasev1.ListDatabasesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	dbs, next, err := s.ops.ListDatabases(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*databasev1.Database, len(dbs))
	for i := range dbs {
		out[i] = databaseToProto(&dbs[i])
	}
	return &databasev1.ListDatabasesResponse{Databases: out, NextPageToken: next}, nil
}

func (s *Server) UpdateDatabase(ctx context.Context, req *databasev1.UpdateDatabaseRequest) (*databasev1.Database, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionUpdate); err != nil {
		return nil, err
	}
	db, err := s.ops.UpdateDatabase(ctx, UpdateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), DatabaseID: req.GetDatabaseId(),
		Resource: req.GetResource(), UpdateMask: req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	changed := slices.Clone(req.GetUpdateMask().GetPaths())
	slices.Sort(changed)
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionUpdate, db.Name,
		databaseEventMetadata(req.GetEnvironmentId(), db, "changed_fields", strings.Join(slices.Compact(changed), ",")))
	return databaseToProto(db), nil
}

func (s *Server) DeleteDatabase(ctx context.Context, req *databasev1.DeleteDatabaseRequest) (*databasev1.DeleteDatabaseResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionDelete); err != nil {
		return nil, err
	}
	if err := s.ops.DeleteDatabase(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionDelete, req.GetDatabaseId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	referers := s.referencingConfigRevisions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	return &databasev1.DeleteDatabaseResponse{ReferencingConfigRevisions: referers}, nil
}

func (s *Server) StopDatabase(ctx context.Context, req *databasev1.StopDatabaseRequest) (*databasev1.Database, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionStop); err != nil {
		return nil, err
	}
	db, err := s.ops.StopDatabase(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionStop, db.Name, eventMetadata("environment_id", req.GetEnvironmentId()))
	return databaseToProto(db), nil
}

func (s *Server) StartDatabase(ctx context.Context, req *databasev1.StartDatabaseRequest) (*databasev1.Database, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionStart); err != nil {
		return nil, err
	}
	db, err := s.ops.StartDatabase(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionStart, db.Name, eventMetadata("environment_id", req.GetEnvironmentId()))
	return databaseToProto(db), nil
}

// connectError maps service errors to Connect codes. The text of an unexpected error is logged
// server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	return connectErrorFor(ctx, s.logger, err)
}

func connectErrorFor(ctx context.Context, logger *slog.Logger, err error) error {
	var notReady *envensure.NamespaceNotReadyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrDatabaseNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrDuplicateName):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrQuotaExceeded), errors.Is(err, ErrLimitExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrDeletionProtected):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonDeletionProtected)
	case errors.Is(err, ErrProjectNotActive), errors.Is(err, ErrDatabaseDeleting), errors.Is(err, ErrBackupInProgress), errors.Is(err, ErrDatabaseStopped):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, ErrStorageNotExpandable), errors.Is(err, ErrBackupRequired),
		errors.Is(err, ErrCredentialsUnavailable), errors.Is(err, ErrNoRecoveryPoint), errors.Is(err, ErrBackupNotConfigured):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrUsageUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, fieldmask.ErrImmutable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrConflict), errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, logger, "database", err)
	}
}

func (s *Server) GetConnectionInfo(ctx context.Context, req *databasev1.GetConnectionInfoRequest) (*databasev1.ConnectionInfo, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	info, err := s.ops.GetConnectionInfo(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &databasev1.ConnectionInfo{
		Host: info.Host, Port: info.Port, Dbname: info.DBName, User: info.User, CaCert: info.CACert, Uri: info.URI,
	}, nil
}

// ReadDatabaseCredentials is the only RPC that returns the password. Each successful call is its
// own audit event; the event never carries the secret.
func (s *Server) ReadDatabaseCredentials(ctx context.Context, req *databasev1.ReadDatabaseCredentialsRequest) (*databasev1.DatabaseCredentials, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCredentialsRead); err != nil {
		return nil, err
	}
	creds, err := s.ops.ReadDatabaseCredentials(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionCredentialsRead, req.GetDatabaseId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	return &databasev1.DatabaseCredentials{User: creds.User, Password: creds.Password, Uri: creds.URI}, nil
}

func (s *Server) RotateDatabaseCredentials(ctx context.Context, req *databasev1.RotateDatabaseCredentialsRequest) (*databasev1.RotateDatabaseCredentialsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCredentialsRotate); err != nil {
		return nil, err
	}
	if err := s.ops.RotateDatabaseCredentials(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionCredentialsRotate, req.GetDatabaseId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	referers := s.referencingConfigRevisions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	return &databasev1.RotateDatabaseCredentialsResponse{ReferencingConfigRevisions: referers}, nil
}

// referencingConfigRevisions is a warning for an operation that already succeeded, so a failure
// to compute it is logged and reported as "none found" rather than failing the operation.
func (s *Server) referencingConfigRevisions(ctx context.Context, projectID, environmentID, databaseID string) []string {
	names, err := s.ops.ReferencingConfigRevisions(ctx, projectID, environmentID, databaseID)
	if err != nil {
		s.logger.WarnContext(ctx, "database: list config revisions referencing database", "database_id", databaseID, "error", err)
		return nil
	}
	return names
}

func (s *Server) ListBackups(ctx context.Context, req *databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	backups, next, err := s.ops.ListBackups(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*databasev1.Backup, len(backups))
	for i, b := range backups {
		out[i] = backupToProto(b)
	}
	return &databasev1.ListBackupsResponse{Backups: out, NextPageToken: next}, nil
}

func (s *Server) TriggerBackup(ctx context.Context, req *databasev1.TriggerBackupRequest) (*databasev1.Backup, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBackupsCreate); err != nil {
		return nil, err
	}
	backup, err := s.ops.TriggerBackup(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionBackup, req.GetDatabaseId(),
		eventMetadata("environment_id", req.GetEnvironmentId(), "backup_id", backup.Name))
	return backupToProto(backup), nil
}

func (s *Server) ListRestorePoints(ctx context.Context, req *databasev1.ListRestorePointsRequest) (*databasev1.RestorePoints, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	points, err := s.ops.ListRestorePoints(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &databasev1.RestorePoints{
		EarliestRecoveryTime:     instantToProto(points.EarliestRecoveryPoint),
		LastSuccessfulBackupTime: instantToProto(points.LastSuccessfulBackup),
	}, nil
}

func (s *Server) GetUsage(ctx context.Context, req *databasev1.GetUsageRequest) (*databasev1.DatabaseUsage, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	usage, err := s.ops.GetUsage(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetDatabaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	resp := &databasev1.DatabaseUsage{
		StorageProvisionedGb:     usage.StorageProvisionedGB,
		LastSuccessfulBackupTime: instantToProto(usage.LastSuccessfulBackup),
	}
	if sample := usage.Sample; sample != nil {
		resp.StorageUsedBytes = &sample.StorageUsedBytes
		resp.Connections = &sample.Connections
		resp.SampleTime = instantToProto(&sample.SampleTime)
	}
	return resp, nil
}

// restoreInputFromProto is nil when the request restores nothing.
func restoreInputFromProto(rf *databasev1.RestoreFrom) *RestoreInput {
	if rf == nil {
		return nil
	}
	in := &RestoreInput{DatabaseID: rf.GetDatabaseId()}
	if rf.GetTargetTime() != nil {
		t := rf.GetTargetTime().AsTime()
		in.TargetTime = &t
	}
	return in
}

func restoreEventMetadata(environmentID string, db *paasv1beta1.Database, restore *RestoreInput) string {
	target := ""
	if restore.TargetTime != nil {
		target = restore.TargetTime.UTC().Format(time.RFC3339)
	}
	return databaseEventMetadata(environmentID, db, "restore_from_database_id", restore.DatabaseID, "target_time", target)
}
