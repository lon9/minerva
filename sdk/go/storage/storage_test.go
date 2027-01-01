package storage_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type mockStorageServer struct {
	storagev1.UnimplementedStorageServiceServer
	createBucket  func(context.Context, *storagev1.CreateBucketRequest) (*storagev1.Bucket, error)
	getBucket     func(context.Context, *storagev1.GetBucketRequest) (*storagev1.Bucket, error)
	listBuckets   func(context.Context, *storagev1.ListBucketsRequest) (*storagev1.ListBucketsResponse, error)
	deleteBucket  func(context.Context, *storagev1.DeleteBucketRequest) (*storagev1.Bucket, error)
	restoreBucket func(context.Context, *storagev1.RestoreBucketRequest) (*storagev1.Bucket, error)

	getStorageCredentials func(context.Context, *storagev1.GetStorageCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error)
}

func (m *mockStorageServer) GetStorageCredentials(ctx context.Context, req *storagev1.GetStorageCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	return m.getStorageCredentials(ctx, req)
}

func (m *mockStorageServer) CreateBucket(ctx context.Context, req *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
	return m.createBucket(ctx, req)
}

func (m *mockStorageServer) GetBucket(ctx context.Context, req *storagev1.GetBucketRequest) (*storagev1.Bucket, error) {
	return m.getBucket(ctx, req)
}

func (m *mockStorageServer) ListBuckets(ctx context.Context, req *storagev1.ListBucketsRequest) (*storagev1.ListBucketsResponse, error) {
	return m.listBuckets(ctx, req)
}

func (m *mockStorageServer) DeleteBucket(ctx context.Context, req *storagev1.DeleteBucketRequest) (*storagev1.DeleteBucketResponse, error) {
	out, err := m.deleteBucket(ctx, req)
	if err != nil {
		return nil, err
	}
	return &storagev1.DeleteBucketResponse{Bucket: out}, nil
}

func (m *mockStorageServer) RestoreBucket(ctx context.Context, req *storagev1.RestoreBucketRequest) (*storagev1.Bucket, error) {
	return m.restoreBucket(ctx, req)
}

func TestCreateBucket_SendsRequestAndReturnsBucket(t *testing.T) {
	// Arrange
	var gotReq *storagev1.CreateBucketRequest
	client := newTestClient(t, &mockStorageServer{
		createBucket: func(_ context.Context, req *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
			gotReq = req
			return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.Name}, nil
		},
	})

	// Act
	bucket, err := client.CreateBucket(context.Background(), &storagev1.CreateBucketRequest{
		ProjectId: "p-1", Name: "assets", EnvironmentRef: "env-1",
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateBucket: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.Name != "assets" || gotReq.EnvironmentRef != "env-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if bucket.Name != "assets" {
		t.Errorf("Name = %q, want assets", bucket.Name)
	}
}

func TestCreateBucket_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockStorageServer{
		createBucket: func(context.Context, *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
			return nil, status.Error(codes.AlreadyExists, "bucket exists")
		},
	})

	// Act
	_, err := client.CreateBucket(context.Background(), &storagev1.CreateBucketRequest{ProjectId: "p-1", Name: "assets"})

	// Assert
	if status.Code(err) != codes.AlreadyExists {
		t.Errorf("code = %v, want AlreadyExists", status.Code(err))
	}
}

func TestGetBucket_SendsProjectAndName(t *testing.T) {
	// Arrange
	var gotReq *storagev1.GetBucketRequest
	client := newTestClient(t, &mockStorageServer{
		getBucket: func(_ context.Context, req *storagev1.GetBucketRequest) (*storagev1.Bucket, error) {
			gotReq = req
			return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName, PhysicalName: "phys"}, nil
		},
	})

	// Act
	bucket, err := client.GetBucket(context.Background(), "p-1", "assets")

	// Assert
	if err != nil {
		t.Fatalf("GetBucket: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.BucketName != "assets" {
		t.Errorf("request = %+v", gotReq)
	}
	if bucket.PhysicalName != "phys" {
		t.Errorf("PhysicalName = %q, want phys", bucket.PhysicalName)
	}
}

func TestListBuckets_IteratesAcrossPages(t *testing.T) {
	// Arrange
	var tokens []string
	client := newTestClient(t, &mockStorageServer{
		listBuckets: func(_ context.Context, req *storagev1.ListBucketsRequest) (*storagev1.ListBucketsResponse, error) {
			tokens = append(tokens, req.PageToken)
			if req.PageToken == "" {
				return &storagev1.ListBucketsResponse{Buckets: []*storagev1.Bucket{{Name: "a"}, {Name: "b"}}, NextPageToken: "t2"}, nil
			}
			return &storagev1.ListBucketsResponse{Buckets: []*storagev1.Bucket{{Name: "c"}}}, nil
		},
	})

	// Act
	var names []string
	for b, err := range client.ListBuckets(context.Background(), "p-1") {
		if err != nil {
			t.Fatalf("ListBuckets: %v", err)
		}
		names = append(names, b.Name)
	}

	// Assert
	if got := len(names); got != 3 || names[0] != "a" || names[2] != "c" {
		t.Errorf("names = %v, want [a b c]", names)
	}
	if len(tokens) != 2 || tokens[1] != "t2" {
		t.Errorf("page tokens = %v, want [\"\" t2]", tokens)
	}
}

func TestListBuckets_YieldsErrorFromServer(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockStorageServer{
		listBuckets: func(context.Context, *storagev1.ListBucketsRequest) (*storagev1.ListBucketsResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no")
		},
	})

	// Act
	var gotErr error
	for _, err := range client.ListBuckets(context.Background(), "p-1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.PermissionDenied {
		t.Errorf("code = %v, want PermissionDenied", status.Code(gotErr))
	}
}

func TestDeleteBucket_SendsProjectAndNameAndReturnsBucket(t *testing.T) {
	// Arrange
	var gotReq *storagev1.DeleteBucketRequest
	client := newTestClient(t, &mockStorageServer{
		deleteBucket: func(_ context.Context, req *storagev1.DeleteBucketRequest) (*storagev1.Bucket, error) {
			gotReq = req
			return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName}, nil
		},
	})

	// Act
	bucket, err := client.DeleteBucket(context.Background(), "p-1", "assets")

	// Assert
	if err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.BucketName != "assets" || bucket.Name != "assets" {
		t.Errorf("request = %+v, bucket = %+v", gotReq, bucket)
	}
}

func TestRestoreBucket_SendsProjectAndNameAndReturnsBucket(t *testing.T) {
	// Arrange
	var gotReq *storagev1.RestoreBucketRequest
	client := newTestClient(t, &mockStorageServer{
		restoreBucket: func(_ context.Context, req *storagev1.RestoreBucketRequest) (*storagev1.Bucket, error) {
			gotReq = req
			return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName}, nil
		},
	})

	// Act
	bucket, err := client.RestoreBucket(context.Background(), "p-1", "assets")

	// Assert
	if err != nil {
		t.Fatalf("RestoreBucket: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.BucketName != "assets" || bucket.Name != "assets" {
		t.Errorf("request = %+v, bucket = %+v", gotReq, bucket)
	}
}

func TestGetStorageCredentials_SendsRequestAndReturnsCredentials(t *testing.T) {
	// Arrange
	var gotReq *storagev1.GetStorageCredentialsRequest
	client := newTestClient(t, &mockStorageServer{
		getStorageCredentials: func(_ context.Context, req *storagev1.GetStorageCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
			gotReq = req
			return &storagev1.GetStorageCredentialsResponse{AccessKeyId: "AK", SecretAccessKey: "SK", SessionToken: "ST", PhysicalBucket: "phys-assets"}, nil
		},
	})

	// Act
	creds, err := client.GetStorageCredentials(context.Background(), "p-1", "assets",
		storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_WRITE)

	// Assert
	if err != nil {
		t.Fatalf("GetStorageCredentials: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.BucketName != "assets" || len(gotReq.Accesses) != 2 ||
		gotReq.Accesses[0] != storagev1.DataAccess_DATA_ACCESS_READ || gotReq.Accesses[1] != storagev1.DataAccess_DATA_ACCESS_WRITE {
		t.Errorf("request = %+v", gotReq)
	}
	if creds.AccessKeyId != "AK" || creds.PhysicalBucket != "phys-assets" {
		t.Errorf("credentials = %+v", creds)
	}
}

func TestGetStorageCredentials_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockStorageServer{
		getStorageCredentials: func(context.Context, *storagev1.GetStorageCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no storage.data.write")
		},
	})

	// Act
	_, err := client.GetStorageCredentials(context.Background(), "p-1", "assets", storagev1.DataAccess_DATA_ACCESS_WRITE)

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("code = %v, want PermissionDenied", status.Code(err))
	}
}
