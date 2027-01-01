package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/fieldmask"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	auditActionClusterStateChange        = "project.clusters.stateChange"
	auditActionClusterLimitsUpdate       = "project.clusters.limitsUpdate"
	auditActionClusterVerificationRecord = "project.clusters.verificationRecord"
	auditActionClusterRemove             = "project.clusters.delete"
	auditResourceCluster                 = "cluster"
)

// clusterOperator changes what the database owns about a cluster (ADR-0146):
// *projectrepo.ClusterRepository.
type clusterOperator interface {
	SetState(ctx context.Context, id string, state projectrepo.ClusterState) (projectrepo.ClusterState, error)
	UpdateLimits(ctx context.Context, id string, limits projectrepo.ClusterLimits) (projectrepo.Cluster, error)
	RecordVerification(ctx context.Context, id, fingerprint string) (projectrepo.Cluster, error)
	Remove(ctx context.Context, id string) error
}

// WithClusterOperator enables SetClusterState, UpdateClusterLimits,
// RecordClusterVerification and RemoveCluster. They also need WithClusterLister, to answer with
// the changed cluster; without either they return Unimplemented.
func WithClusterOperator(o clusterOperator) PlatformOption {
	return func(s *PlatformServer) { s.clusterOps = o }
}

// WithUnusedCluster names a cluster this Platform never places on, so
// SetClusterState refuses to make it ACTIVE: the startup sync would drain it
// again at the next restart.
func WithUnusedCluster(id string) PlatformOption {
	return func(s *PlatformServer) { s.unusedClusterID = id }
}

// WithConfiguredClusters reads the IDs of project-admin's cluster list, which
// the sync of its file registers (ClusterListFile.IDs). RemoveCluster refuses one of them, and
// SetClusterState activates no other cluster but the bundled one: a cluster
// taken out of the list is being removed (ADR-0147).
func WithConfiguredClusters(ids func() []string) PlatformOption {
	return func(s *PlatformServer) { s.configuredClusters = ids }
}

// RemoveCluster takes a cluster that never took a Project out of the registry
// (ADR-0147). It changes nothing else. Operator only.
func (s *PlatformServer) RemoveCluster(ctx context.Context, req *projectv1.RemoveClusterRequest) (*projectv1.RemoveClusterResponse, error) {
	id := req.GetClusterId()
	c, err := s.requireClusterOperator(caller.RequestHeaders(ctx), id)
	if err != nil {
		return nil, err
	}
	switch {
	case id == BundledClusterID:
		return nil, connect.Errorf(connect.CodeFailedPrecondition,
			"cluster %q is the Platform's own and stays registered", id)
	case s.configuredClusters != nil && slices.Contains(s.configuredClusters(), id):
		return nil, connect.Errorf(connect.CodeFailedPrecondition,
			"cluster %q is still in project-admin's cluster list, which would register it again: remove it there first", id)
	}
	err = s.clusterOps.Remove(ctx, id)
	s.recordClusterAction(ctx, c, auditActionClusterRemove, id, struct{}{}, err)
	if err != nil {
		return nil, clusterOperationError(err)
	}
	return &projectv1.RemoveClusterResponse{}, nil
}

// SetClusterState moves a cluster between STANDBY, ACTIVE and DRAINING
// (ADR-0146 section 2). An Operator or the cluster automation (ADR-0147).
func (s *PlatformServer) SetClusterState(ctx context.Context, req *projectv1.SetClusterStateRequest) (*projectv1.SetClusterStateResponse, error) {
	id := req.GetClusterId()
	c, err := s.requireClusterAutomation(caller.RequestHeaders(ctx), id)
	if err != nil {
		return nil, err
	}
	state := projectrepo.ClusterState(req.GetState())
	switch state {
	case projectrepo.ClusterStandby, projectrepo.ClusterActive, projectrepo.ClusterDraining:
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "state must be STANDBY, ACTIVE or DRAINING")
	}
	if state == projectrepo.ClusterActive && id == s.unusedClusterID {
		return nil, connect.Errorf(connect.CodeFailedPrecondition,
			"cluster %q is not used by this Platform (PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED)", id)
	}
	if state == projectrepo.ClusterActive && s.configuredClusters != nil && !isConfigured(s.configuredClusters(), id) {
		return nil, connect.Errorf(connect.CodeFailedPrecondition,
			"cluster %q is not in project-admin's cluster list", id)
	}
	previous, err := s.clusterOps.SetState(ctx, id, state)
	s.recordClusterAction(ctx, c, auditActionClusterStateChange, id, struct {
		From string `json:"from,omitempty"`
		To   string `json:"to"`
	}{string(previous), string(state)}, err)
	if err != nil {
		return nil, clusterOperationError(err)
	}
	info, err := s.clusterInfoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &projectv1.SetClusterStateResponse{Cluster: info}, nil
}

// UpdateClusterLimits changes a cluster's placement and capacity lines.
// Operator only.
func (s *PlatformServer) UpdateClusterLimits(ctx context.Context, req *projectv1.UpdateClusterLimitsRequest) (*projectv1.UpdateClusterLimitsResponse, error) {
	id := req.GetClusterId()
	c, err := s.requireClusterOperator(caller.RequestHeaders(ctx), id)
	if err != nil {
		return nil, err
	}
	limits, err := clusterLimitsFromMask(req.GetResource(), req.GetUpdateMask())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	_, err = s.clusterOps.UpdateLimits(ctx, id, limits)
	s.recordClusterAction(ctx, c, auditActionClusterLimitsUpdate, id, struct {
		PlacementUnits    *int `json:"placement_units,omitempty"`
		CapacityUnits     *int `json:"capacity_units,omitempty"`
		FunctionPlacement *int `json:"function_placement,omitempty"`
		FunctionCapacity  *int `json:"function_capacity,omitempty"`
	}{limits.PlacementUnits, limits.CapacityUnits, limits.FunctionPlacement, limits.FunctionCapacity}, err)
	if err != nil {
		return nil, clusterOperationError(err)
	}
	info, err := s.clusterInfoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &projectv1.UpdateClusterLimitsResponse{Cluster: info}, nil
}

// RecordClusterVerification records an acceptance check the caller ran
// (ADR-0147 section 4); the Platform does not repeat it. An Operator or the
// cluster automation.
func (s *PlatformServer) RecordClusterVerification(ctx context.Context, req *projectv1.RecordClusterVerificationRequest) (*projectv1.RecordClusterVerificationResponse, error) {
	id, fingerprint := req.GetClusterId(), req.GetConnectionFingerprint()
	c, err := s.requireClusterAutomation(caller.RequestHeaders(ctx), id)
	if err != nil {
		return nil, err
	}
	if fingerprint == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "connection_fingerprint is required")
	}
	_, err = s.clusterOps.RecordVerification(ctx, id, fingerprint)
	s.recordClusterAction(ctx, c, auditActionClusterVerificationRecord, id, struct {
		ConnectionFingerprint string `json:"connection_fingerprint"`
	}{truncateUTF8(fingerprint, maxAuditNameBytes)}, err)
	if err != nil {
		return nil, clusterOperationError(err)
	}
	info, err := s.clusterInfoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &projectv1.RecordClusterVerificationResponse{Cluster: info}, nil
}

// requireClusterOperator is the preamble of a change only a human Operator
// makes: the guard first, then wiring and the cluster ID.
func (s *PlatformServer) requireClusterOperator(h caller.Headers, clusterID string) (caller.Caller, error) {
	c, err := caller.FromHeaders(h)
	if err != nil {
		return caller.Caller{}, err
	}
	if err := c.RequireOperator(); err != nil {
		return caller.Caller{}, err
	}
	return c, s.checkClusterChange(clusterID)
}

// requireClusterAutomation is requireClusterOperator for the changes the join
// commands make from CI. Which trusted service gets here is
// PlatformBindingPolicy's decision.
func (s *PlatformServer) requireClusterAutomation(h caller.Headers, clusterID string) (caller.Caller, error) {
	c, err := caller.FromHeaders(h)
	if err != nil {
		return caller.Caller{}, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return caller.Caller{}, err
	}
	return c, s.checkClusterChange(clusterID)
}

func (s *PlatformServer) checkClusterChange(clusterID string) error {
	if s.clusterOps == nil || s.clusters == nil {
		return connect.NewError(connect.CodeUnimplemented, "cluster management is not enabled")
	}
	if len(clusterID) > maxClusterIDLength || !dns1035Label.MatchString(clusterID) {
		return connect.NewError(connect.CodeInvalidArgument, "cluster_id must be a DNS-1035 label")
	}
	return nil
}

// recordClusterAction audits a change, including the ones that failed. A cluster belongs to no Project, so the event is platform-scope.
func (s *PlatformServer) recordClusterAction(ctx context.Context, c caller.Caller, action, clusterID string, metadata any, opErr error) {
	outcome := auditlog.OutcomeSuccess
	if opErr != nil {
		outcome = auditlog.OutcomeError
	}
	actorType := auditlog.ActorOperator
	if !c.IsOperator {
		actorType = auditlog.ActorServiceAccount
	}
	b, err := json.Marshal(metadata)
	if err != nil {
		slog.Error("project: encode cluster audit metadata", "cluster_id", clusterID, "error", err)
		return
	}
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    InternalProjectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceCluster,
		ResourceID:   clusterID,
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(string(b), c.ClientID),
	})
}

func clusterOperationError(err error) error {
	switch {
	case errors.Is(err, projectrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, "cluster not found")
	case errors.Is(err, projectrepo.ErrClusterTransition),
		errors.Is(err, projectrepo.ErrClusterNotVerified),
		errors.Is(err, projectrepo.ErrClusterNotRemovable),
		errors.Is(err, projectrepo.ErrStaleFingerprint):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrInvalidClusterLimits):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrClusterChanged):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	default:
		slog.Error("project: change cluster", "error", err)
		return connect.NewError(connect.CodeInternal, "internal error")
	}
}

// clusterLimitsFromMask reads the lines update_mask names from resource. Only
// the four lines can be changed; a line not named stays as it is.
func intPtr(v int32) *int {
	n := int(v)
	return &n
}

func clusterLimitsFromMask(resource *projectv1.ClusterInfo, mask *fieldmaskpb.FieldMask) (projectrepo.ClusterLimits, error) {
	var limits projectrepo.ClusterLimits
	if resource == nil {
		resource = &projectv1.ClusterInfo{}
	}
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return limits, err
	}
	for _, path := range paths {
		switch path {
		case "placement_units":
			limits.PlacementUnits = intPtr(resource.GetPlacementUnits())
		case "capacity_units":
			limits.CapacityUnits = intPtr(resource.GetCapacityUnits())
		case "function_placement":
			limits.FunctionPlacement = intPtr(resource.GetFunctionPlacement())
		case "function_capacity":
			limits.FunctionCapacity = intPtr(resource.GetFunctionCapacity())
		default:
			return limits, fmt.Errorf("%w: only placement_units, capacity_units, function_placement and function_capacity can be updated, got %q", fieldmask.ErrInvalidMask, path)
		}
	}
	return limits, nil
}
