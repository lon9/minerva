package build

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

// sourceUploader is the part of SourceStore CreateSourceUpload needs.
type sourceUploader interface {
	UploadURL(ctx context.Context, projectID, ref string, sizeBytes int64) (PresignedURL, error)
}

// WithSourceUploads enables CreateSourceUpload.
func WithSourceUploads(u sourceUploader) ServerOption {
	return func(s *Server) { s.uploads = u }
}

// CreateSourceUpload issues a URL to upload local source and the reference a build takes it by.
// It needs the permission to start a build, which is the only use of the upload.
func (s *Server) CreateSourceUpload(ctx context.Context, req *buildv1.CreateSourceUploadRequest) (*buildv1.SourceUpload, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBuildsCreate); err != nil {
		return nil, err
	}
	if s.uploads == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "build: source uploads are not configured on this platform")
	}
	size, sum := req.GetSizeBytes(), req.GetSha256()
	if size <= 0 || size > MaxSourceBytes {
		return nil, s.connectError(ctx, invalidArgument("size_bytes must be between 1 and %d", MaxSourceBytes))
	}
	if !sha256Pattern.MatchString(sum) {
		return nil, s.connectError(ctx, invalidArgument("sha256 must be 64 lowercase hex characters"))
	}
	ref := uuid.NewString() + "." + sum
	url, err := s.uploads.UploadURL(ctx, req.GetProjectId(), ref, size)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionSourceUpload, ref, "")
	return &buildv1.SourceUpload{
		TarballObjectRef: ref, UploadUrl: url.URL, ExpireTime: timestamppb.New(url.Expires),
	}, nil
}
