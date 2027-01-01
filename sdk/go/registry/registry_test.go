package registry_test

import (
	"context"
	"iter"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

type mockRegistryServer struct {
	registryv1.UnimplementedRegistryServiceServer
	listRepositories func(context.Context, *registryv1.ListRepositoriesRequest) (*registryv1.ListRepositoriesResponse, error)
	listTags         func(context.Context, *registryv1.ListTagsRequest) (*registryv1.ListTagsResponse, error)
	deleteRepository func(context.Context, *registryv1.DeleteRepositoryRequest) (*registryv1.DeleteRepositoryResponse, error)
	deleteTag        func(context.Context, *registryv1.DeleteTagRequest) (*registryv1.DeleteTagResponse, error)
}

func (m *mockRegistryServer) ListRepositories(ctx context.Context, req *registryv1.ListRepositoriesRequest) (*registryv1.ListRepositoriesResponse, error) {
	return m.listRepositories(ctx, req)
}

func (m *mockRegistryServer) ListTags(ctx context.Context, req *registryv1.ListTagsRequest) (*registryv1.ListTagsResponse, error) {
	return m.listTags(ctx, req)
}

func (m *mockRegistryServer) DeleteRepository(ctx context.Context, req *registryv1.DeleteRepositoryRequest) (*registryv1.DeleteRepositoryResponse, error) {
	return m.deleteRepository(ctx, req)
}

func (m *mockRegistryServer) DeleteTag(ctx context.Context, req *registryv1.DeleteTagRequest) (*registryv1.DeleteTagResponse, error) {
	return m.deleteTag(ctx, req)
}

func TestListRepositories_SendsProjectAndReturnsNames(t *testing.T) {
	// Arrange
	var gotReq *registryv1.ListRepositoriesRequest
	client := newTestClient(t, &mockRegistryServer{
		listRepositories: func(_ context.Context, req *registryv1.ListRepositoriesRequest) (*registryv1.ListRepositoriesResponse, error) {
			gotReq = req
			return &registryv1.ListRepositoriesResponse{Repositories: []string{"api", "team/web"}}, nil
		},
	})

	// Act
	repos, err := collect(client.ListRepositories(context.Background(), "p-1"))

	// Assert
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if gotReq.ProjectId != "p-1" {
		t.Errorf("ProjectId = %q, want p-1", gotReq.ProjectId)
	}
	if len(repos) != 2 || repos[0] != "api" || repos[1] != "team/web" {
		t.Errorf("repos = %v, want [api team/web]", repos)
	}
}

func TestListTags_SendsIdentifiersAndPropagatesNotFound(t *testing.T) {
	// Arrange
	var gotReq *registryv1.ListTagsRequest
	client := newTestClient(t, &mockRegistryServer{
		listTags: func(_ context.Context, req *registryv1.ListTagsRequest) (*registryv1.ListTagsResponse, error) {
			gotReq = req
			return nil, status.Error(codes.NotFound, "no such repository")
		},
	})

	// Act
	_, err := collect(client.ListTags(context.Background(), "p-1", "api"))

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Fatalf("code = %v, want NotFound (err=%v)", status.Code(err), err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.RepositoryName != "api" {
		t.Errorf("request = %+v", gotReq)
	}
}

func TestDeleteRepository_ReturnsDeletedTagCount(t *testing.T) {
	// Arrange
	var gotReq *registryv1.DeleteRepositoryRequest
	client := newTestClient(t, &mockRegistryServer{
		deleteRepository: func(_ context.Context, req *registryv1.DeleteRepositoryRequest) (*registryv1.DeleteRepositoryResponse, error) {
			gotReq = req
			return &registryv1.DeleteRepositoryResponse{DeletedTagCount: 3}, nil
		},
	})

	// Act
	n, err := client.DeleteRepository(context.Background(), "p-1", "api")

	// Assert
	if err != nil {
		t.Fatalf("DeleteRepository: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.RepositoryName != "api" {
		t.Errorf("request = %+v", gotReq)
	}
	if n != 3 {
		t.Errorf("deleted tag count = %d, want 3", n)
	}
}

func TestDeleteTag_SendsIdentifiersAndPropagatesPermissionDenied(t *testing.T) {
	// Arrange
	var gotReq *registryv1.DeleteTagRequest
	client := newTestClient(t, &mockRegistryServer{
		deleteTag: func(_ context.Context, req *registryv1.DeleteTagRequest) (*registryv1.DeleteTagResponse, error) {
			gotReq = req
			return nil, status.Error(codes.PermissionDenied, "denied")
		},
	})

	// Act
	err := client.DeleteTag(context.Background(), "p-1", "api", "v1")

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied (err=%v)", status.Code(err), err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.RepositoryName != "api" || gotReq.TagName != "v1" {
		t.Errorf("request = %+v", gotReq)
	}
}

func TestListRepositories_FollowsNextPageTokenUntilExhausted(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockRegistryServer{
		listRepositories: func(_ context.Context, req *registryv1.ListRepositoriesRequest) (*registryv1.ListRepositoriesResponse, error) {
			if req.PageToken == "" {
				return &registryv1.ListRepositoriesResponse{Repositories: []string{"a", "b"}, NextPageToken: "t1"}, nil
			}
			return &registryv1.ListRepositoriesResponse{Repositories: []string{"c"}}, nil
		},
	})

	// Act
	repos, err := collect(client.ListRepositories(context.Background(), "p-1"))

	// Assert
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if len(repos) != 3 || repos[2] != "c" {
		t.Errorf("repos = %v, want [a b c]", repos)
	}
}

func TestListTags_FollowsNextPageTokenUntilExhausted(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockRegistryServer{
		listTags: func(_ context.Context, req *registryv1.ListTagsRequest) (*registryv1.ListTagsResponse, error) {
			if req.PageToken == "" {
				return &registryv1.ListTagsResponse{Tags: []string{"v1"}, NextPageToken: "t1"}, nil
			}
			return &registryv1.ListTagsResponse{Tags: []string{"v2"}}, nil
		},
	})

	// Act
	tags, err := collect(client.ListTags(context.Background(), "p-1", "api"))

	// Assert
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(tags) != 2 || tags[1] != "v2" {
		t.Errorf("tags = %v, want [v1 v2]", tags)
	}
}

func collect(seq iter.Seq2[string, error]) ([]string, error) {
	var out []string
	for v, err := range seq {
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
