package application

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// volumeOps is the subset of *VolumeService the Connect handler needs.
type volumeOps interface {
	CreateVolume(ctx context.Context, in VolumeCreateInput) (*VolumeView, error)
	GetVolume(ctx context.Context, projectID, environmentID, volumeID string) (*VolumeView, error)
	ListVolumes(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]VolumeView, string, error)
	UpdateVolume(ctx context.Context, in VolumeUpdateInput) (*VolumeView, error)
	DeleteVolume(ctx context.Context, projectID, environmentID, volumeID string) error
}

var _ applicationv1connect.VolumeServiceHandler = (*Server)(nil)

// WithVolumes makes the Server also serve VolumeService from volumes. Without it every
// VolumeService RPC answers UNIMPLEMENTED.
func WithVolumes(volumes volumeOps) ServerOption {
	return func(s *Server) { s.volumes = volumes }
}

// authorizeVolumes denies without permission first and only then reports that Volumes are not
// configured, so an unauthorised caller learns nothing about the deployment.
func (s *Server) authorizeVolumes(ctx context.Context, projectID, permissionKey string) error {
	if err := s.requirePermission(ctx, projectID, permissionKey); err != nil {
		return err
	}
	if s.volumes == nil {
		return connect.NewError(connect.CodeUnimplemented, "application: volumes are not enabled on this server")
	}
	return nil
}

func (s *Server) CreateVolume(ctx context.Context, req *applicationv1.CreateVolumeRequest) (*applicationv1.Volume, error) {
	if err := s.authorizeVolumes(ctx, req.GetProjectId(), PermissionVolumesCreate); err != nil {
		return nil, err
	}
	// What a Task owns is deleted without anyone asking again, so creating it needs the permission
	// to delete it (ADR-0157).
	if req.GetTaskId() != "" {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVolumesDelete); err != nil {
			return nil, err
		}
	}
	var protection *bool
	if req.DeletionProtection != nil {
		v := req.GetDeletionProtection()
		protection = &v
	}
	view, err := s.volumes.CreateVolume(ctx, VolumeCreateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), Name: req.GetName(),
		DisplayName: req.GetDisplayName(), SizeGB: req.GetSizeGb(), DeletionProtection: protection,
		AccessMode: accessModeFromProto(req.GetAccessMode()),
		TaskID:     req.GetTaskId(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionVolumeCreate, auditResourceVolume, view.Volume.Name,
		volumeEventMetadata(req.GetEnvironmentId(), view.Volume.Spec.DisplayName, view.Volume.Spec.SizeGB))
	return volumeToProto(view), nil
}

func (s *Server) GetVolume(ctx context.Context, req *applicationv1.GetVolumeRequest) (*applicationv1.Volume, error) {
	if err := s.authorizeVolumes(ctx, req.GetProjectId(), PermissionVolumesRead); err != nil {
		return nil, err
	}
	view, err := s.volumes.GetVolume(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetVolumeId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return volumeToProto(view), nil
}

func (s *Server) ListVolumes(ctx context.Context, req *applicationv1.ListVolumesRequest) (*applicationv1.ListVolumesResponse, error) {
	if err := s.authorizeVolumes(ctx, req.GetProjectId(), PermissionVolumesRead); err != nil {
		return nil, err
	}
	views, next, err := s.volumes.ListVolumes(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.Volume, len(views))
	for i := range views {
		out[i] = volumeToProto(&views[i])
	}
	return &applicationv1.ListVolumesResponse{Volumes: out, NextPageToken: next}, nil
}

func (s *Server) UpdateVolume(ctx context.Context, req *applicationv1.UpdateVolumeRequest) (*applicationv1.Volume, error) {
	if err := s.authorizeVolumes(ctx, req.GetProjectId(), PermissionVolumesUpdate); err != nil {
		return nil, err
	}
	view, err := s.volumes.UpdateVolume(ctx, VolumeUpdateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), VolumeID: req.GetVolumeId(),
		Resource: req.GetResource(), UpdateMask: req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionVolumeUpdate, auditResourceVolume, view.Volume.Name,
		volumeEventMetadata(req.GetEnvironmentId(), view.Volume.Spec.DisplayName, view.Volume.Spec.SizeGB))
	return volumeToProto(view), nil
}

func (s *Server) DeleteVolume(ctx context.Context, req *applicationv1.DeleteVolumeRequest) (*applicationv1.DeleteVolumeResponse, error) {
	if err := s.authorizeVolumes(ctx, req.GetProjectId(), PermissionVolumesDelete); err != nil {
		return nil, err
	}
	if err := s.volumes.DeleteVolume(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetVolumeId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionVolumeDelete, auditResourceVolume, req.GetVolumeId(),
		volumeEventMetadata(req.GetEnvironmentId(), "", 0))
	return &applicationv1.DeleteVolumeResponse{}, nil
}

// requireMountPermission denies unless the caller may attach Volumes. Attaching one exposes its
// data to the workload's code, so it needs more than the write permission of the workload.
func (s *Server) requireMountPermission(ctx context.Context, projectID string) error {
	return s.requirePermission(ctx, projectID, PermissionVolumesMount)
}

// maskNames reports whether an update_mask names field, a path under it, or everything ("*").
func maskNames(paths []string, field string) bool {
	for _, p := range paths {
		if p == "*" || p == field || strings.HasPrefix(p, field+".") {
			return true
		}
	}
	return false
}
