package storage_test

import (
	"context"
	"testing"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type objectServer struct{ mockStorageServer }

func (*objectServer) PutObject(_ context.Context, r *storagev1.PutObjectRequest) (*storagev1.PutObjectResponse, error) {
	return &storagev1.PutObjectResponse{Object: &storagev1.ObjectInfo{Key: r.Key, Size: int64(len(r.GetText()))}}, nil
}

func (*objectServer) GetObject(_ context.Context, r *storagev1.GetObjectRequest) (*storagev1.GetObjectResponse, error) {
	return &storagev1.GetObjectResponse{Content: &storagev1.GetObjectResponse_Text{Text: r.BucketName + "/" + r.Key}}, nil
}

func (*objectServer) ListObjects(_ context.Context, r *storagev1.ListObjectsRequest) (*storagev1.ListObjectsResponse, error) {
	if r.PageToken == "" {
		return &storagev1.ListObjectsResponse{Objects: []*storagev1.ObjectInfo{{Key: r.Prefix + "1"}}, NextPageToken: "t"}, nil
	}
	return &storagev1.ListObjectsResponse{Objects: []*storagev1.ObjectInfo{{Key: r.Prefix + "2"}}}, nil
}

func TestObjects_PutGetAndIterateEveryPage(t *testing.T) {
	// Arrange
	client := newTestClient(t, &objectServer{})
	ctx := context.Background()

	// Act
	info, err := client.PutObject(ctx, &storagev1.PutObjectRequest{ProjectId: "p", BucketName: "b", Key: "k", Content: &storagev1.PutObjectRequest_Text{Text: "abc"}})
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	got, err := client.GetObject(ctx, "p", "b", "k")
	if err != nil {
		t.Fatalf("GetObject: %v", err)
	}
	var keys []string
	for o, err := range client.ListObjects(ctx, "p", "b", "r/") {
		if err != nil {
			t.Fatalf("ListObjects: %v", err)
		}
		keys = append(keys, o.Key)
	}

	// Assert
	if info.Size != 3 || got.GetText() != "b/k" || len(keys) != 2 || keys[1] != "r/2" {
		t.Errorf("info = %v, got = %q, keys = %v", info, got.GetText(), keys)
	}
}
