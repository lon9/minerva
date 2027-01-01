package storage

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// Audit actions of the object RPCs. The metadata carries the key and size,
// never the content.
const (
	auditActionObjectPut = "storage.objects.write"
	auditActionObjectGet = "storage.objects.read"

	defaultTextContentType = "text/plain; charset=utf-8"
	defaultDataContentType = "application/octet-stream"
)

// objectOps reads and writes small objects (Service does).
type objectOps interface {
	PutObject(ctx context.Context, projectID, bucketName, key, contentType string, content []byte) (ObjectInfo, error)
	GetObject(ctx context.Context, projectID, bucketName, key string) (Object, error)
	ListObjects(ctx context.Context, projectID, bucketName, prefix, pageToken string, pageSize int) ([]ObjectInfo, string, error)
}

// WithObjects enables PutObject, GetObject and ListObjects. Without it they
// answer UNAVAILABLE.
func WithObjects(o objectOps) ServerOption {
	return func(s *Server) { s.objects = o }
}

// The object RPCs require two permissions: storage.objects.* opens this path
// through the service, and storage.data.* is what every path to a bucket's
// contents requires, so holding the first alone is never a way around it.
func (s *Server) PutObject(ctx context.Context, req *storagev1.PutObjectRequest) (*storagev1.PutObjectResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionObjectsWrite); err != nil {
		return nil, err
	}
	if err := s.requirePermission(ctx, projectID, PermissionDataWrite); err != nil {
		return nil, err
	}
	var content []byte
	var contentType string
	switch c := req.GetContent().(type) {
	case *storagev1.PutObjectRequest_Text:
		content, contentType = []byte(c.Text), defaultTextContentType
	case *storagev1.PutObjectRequest_Data:
		content, contentType = c.Data, defaultDataContentType
	default:
		return nil, s.connectError(ctx, invalidArgument("set either text or data"))
	}
	if t := req.GetContentType(); t != "" {
		contentType = t
	}
	if s.objects == nil {
		return nil, s.connectError(ctx, ErrObjectStoreUnavailable)
	}
	info, err := s.objects.PutObject(ctx, projectID, req.GetBucketName(), req.GetKey(), contentType, content)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, projectID, auditActionObjectPut, req.GetBucketName(), objectEventMetadata(info.Key, info.Size))
	return &storagev1.PutObjectResponse{Object: objectInfoToProto(info)}, nil
}

func (s *Server) GetObject(ctx context.Context, req *storagev1.GetObjectRequest) (*storagev1.GetObjectResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionObjectsRead); err != nil {
		return nil, err
	}
	if err := s.requirePermission(ctx, projectID, PermissionDataRead); err != nil {
		return nil, err
	}
	if s.objects == nil {
		return nil, s.connectError(ctx, ErrObjectStoreUnavailable)
	}
	object, err := s.objects.GetObject(ctx, projectID, req.GetBucketName(), req.GetKey())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, projectID, auditActionObjectGet, req.GetBucketName(), objectEventMetadata(object.Key, object.Size))
	resp := &storagev1.GetObjectResponse{Object: objectInfoToProto(object.ObjectInfo), ContentType: object.ContentType}
	if utf8.Valid(object.Content) {
		resp.Content = &storagev1.GetObjectResponse_Text{Text: string(object.Content)}
	} else {
		resp.Content = &storagev1.GetObjectResponse_Data{Data: object.Content}
	}
	return resp, nil
}

func (s *Server) ListObjects(ctx context.Context, req *storagev1.ListObjectsRequest) (*storagev1.ListObjectsResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionObjectsRead); err != nil {
		return nil, err
	}
	if err := s.requirePermission(ctx, projectID, PermissionDataRead); err != nil {
		return nil, err
	}
	if s.objects == nil {
		return nil, s.connectError(ctx, ErrObjectStoreUnavailable)
	}
	objects, next, err := s.objects.ListObjects(ctx, projectID, req.GetBucketName(), req.GetPrefix(), req.GetPageToken(), int(req.GetPageSize()))
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*storagev1.ObjectInfo, len(objects))
	for i, o := range objects {
		out[i] = objectInfoToProto(o)
	}
	return &storagev1.ListObjectsResponse{Objects: out, NextPageToken: next}, nil
}

func objectInfoToProto(o ObjectInfo) *storagev1.ObjectInfo {
	out := &storagev1.ObjectInfo{Key: o.Key, Size: o.Size}
	if !o.UpdateTime.IsZero() {
		out.UpdateTime = timestamppb.New(o.UpdateTime)
	}
	return out
}

func objectEventMetadata(key string, size int64) string {
	b, err := json.Marshal(struct {
		Key  string `json:"key"`
		Size int64  `json:"size"`
	}{Key: truncateUTF8(key, maxAuditFieldBytes), Size: size})
	if err != nil {
		return ""
	}
	return string(b)
}
