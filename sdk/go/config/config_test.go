package config_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

type mockConfigServer struct {
	configv1.UnimplementedConfigServiceServer
	create func(context.Context, *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error)
	get    func(context.Context, *configv1.GetConfigRevisionRequest) (*configv1.ConfigRevision, error)
	list   func(context.Context, *configv1.ListConfigRevisionsRequest) (*configv1.ListConfigRevisionsResponse, error)
	del    func(context.Context, *configv1.DeleteConfigRevisionRequest) (*configv1.DeleteConfigRevisionResponse, error)
}

func (m *mockConfigServer) CreateConfigRevision(ctx context.Context, req *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	return m.create(ctx, req)
}

func (m *mockConfigServer) GetConfigRevision(ctx context.Context, req *configv1.GetConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	return m.get(ctx, req)
}

func (m *mockConfigServer) ListConfigRevisions(ctx context.Context, req *configv1.ListConfigRevisionsRequest) (*configv1.ListConfigRevisionsResponse, error) {
	return m.list(ctx, req)
}

func (m *mockConfigServer) DeleteConfigRevision(ctx context.Context, req *configv1.DeleteConfigRevisionRequest) (*configv1.DeleteConfigRevisionResponse, error) {
	return m.del(ctx, req)
}

func TestCreateConfigRevision_SendsRequestAndReturnsRevision(t *testing.T) {
	// Arrange
	var gotReq *configv1.CreateConfigRevisionRequest
	client := newTestClient(t, &mockConfigServer{
		create: func(_ context.Context, req *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error) {
			gotReq = req
			return &configv1.ConfigRevision{Name: "app-1", ConfigName: "app", Revision: 1, SecretRefs: []*configv1.SecretRef{{Name: "TOKEN", Secret: "token", Version: 1}}}, nil
		},
	})

	// Act
	rev, err := client.CreateConfigRevision(context.Background(), &configv1.CreateConfigRevisionRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", ConfigName: "app",
		Data: map[string]string{"LOG_LEVEL": "debug"}, SecretRefs: []*configv1.SecretRef{{Name: "TOKEN", Secret: "token", Version: 1}},
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateConfigRevision: %v", err)
	}
	if gotReq.GetConfigName() != "app" || gotReq.GetSecretRefs()[0].GetSecret() != "token" || gotReq.GetData()["LOG_LEVEL"] != "debug" {
		t.Errorf("request = %+v", gotReq)
	}
	if rev.GetName() != "app-1" {
		t.Errorf("Name = %q, want app-1", rev.GetName())
	}
}

func TestGetConfigRevision_SendsIDsAndName(t *testing.T) {
	// Arrange
	var gotReq *configv1.GetConfigRevisionRequest
	client := newTestClient(t, &mockConfigServer{
		get: func(_ context.Context, req *configv1.GetConfigRevisionRequest) (*configv1.ConfigRevision, error) {
			gotReq = req
			return &configv1.ConfigRevision{Name: req.GetConfigRevisionName()}, nil
		},
	})

	// Act
	rev, err := client.GetConfigRevision(context.Background(), "p-1", "env-1", "app-2")

	// Assert
	if err != nil {
		t.Fatalf("GetConfigRevision: %v", err)
	}
	if gotReq.GetProjectId() != "p-1" || gotReq.GetEnvironmentId() != "env-1" || gotReq.GetConfigRevisionName() != "app-2" {
		t.Errorf("request = %+v", gotReq)
	}
	if rev.GetName() != "app-2" {
		t.Errorf("Name = %q", rev.GetName())
	}
}

func TestListConfigRevisions_FollowsPagesAndFiltersByConfigName(t *testing.T) {
	// Arrange
	var tokens, names []string
	client := newTestClient(t, &mockConfigServer{
		list: func(_ context.Context, req *configv1.ListConfigRevisionsRequest) (*configv1.ListConfigRevisionsResponse, error) {
			tokens = append(tokens, req.GetPageToken())
			names = append(names, req.GetConfigName())
			if req.GetPageToken() == "" {
				return &configv1.ListConfigRevisionsResponse{
					ConfigRevisions: []*configv1.ConfigRevision{{Name: "app-1"}}, NextPageToken: "t2",
				}, nil
			}
			return &configv1.ListConfigRevisionsResponse{ConfigRevisions: []*configv1.ConfigRevision{{Name: "app-2"}}}, nil
		},
	})

	// Act
	var got []string
	for rev, err := range client.ListConfigRevisions(context.Background(), "p-1", "env-1", "app") {
		if err != nil {
			t.Fatalf("ListConfigRevisions: %v", err)
		}
		got = append(got, rev.GetName())
	}

	// Assert
	if len(got) != 2 || got[0] != "app-1" || got[1] != "app-2" {
		t.Errorf("revisions = %v, want [app-1 app-2]", got)
	}
	if len(tokens) != 2 || tokens[1] != "t2" {
		t.Errorf("page tokens = %v, want [\"\" t2]", tokens)
	}
	for _, n := range names {
		if n != "app" {
			t.Errorf("config_name = %q, want app on every page", n)
		}
	}
}

func TestDeleteConfigRevision_PropagatesFailedPrecondition(t *testing.T) {
	// Arrange
	var gotReq *configv1.DeleteConfigRevisionRequest
	client := newTestClient(t, &mockConfigServer{
		del: func(_ context.Context, req *configv1.DeleteConfigRevisionRequest) (*configv1.DeleteConfigRevisionResponse, error) {
			gotReq = req
			return nil, status.Error(codes.FailedPrecondition, "referenced by a Release")
		},
	})

	// Act
	err := client.DeleteConfigRevision(context.Background(), "p-1", "env-1", "app-1")

	// Assert
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("code = %v, want FailedPrecondition", status.Code(err))
	}
	if gotReq.GetConfigRevisionName() != "app-1" {
		t.Errorf("request = %+v", gotReq)
	}
}
