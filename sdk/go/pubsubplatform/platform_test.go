package pubsubplatform_test

import (
	"context"
	"testing"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type mockServer struct {
	pubsubv1.UnimplementedPubSubPlatformAdminServiceServer
	listAll func(*pubsubv1.ListAllAccountsRequest) (*pubsubv1.ListAllAccountsResponse, error)
	suspend func(*pubsubv1.SuspendAccountRequest) (*pubsubv1.PubSubAccount, error)
	resume  func(*pubsubv1.ResumeAccountRequest) (*pubsubv1.PubSubAccount, error)
}

func (m *mockServer) ListAllAccounts(_ context.Context, r *pubsubv1.ListAllAccountsRequest) (*pubsubv1.ListAllAccountsResponse, error) {
	return m.listAll(r)
}
func (m *mockServer) SuspendAccount(_ context.Context, r *pubsubv1.SuspendAccountRequest) (*pubsubv1.PubSubAccount, error) {
	return m.suspend(r)
}
func (m *mockServer) ResumeAccount(_ context.Context, r *pubsubv1.ResumeAccountRequest) (*pubsubv1.PubSubAccount, error) {
	return m.resume(r)
}

func TestListAllAccounts_PassesFiltersAndFollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*pubsubv1.ListAllAccountsRequest
	client := newTestClient(t, &mockServer{
		listAll: func(r *pubsubv1.ListAllAccountsRequest) (*pubsubv1.ListAllAccountsResponse, error) {
			seen = append(seen, r)
			if r.PageToken == "" {
				return &pubsubv1.ListAllAccountsResponse{Accounts: []*pubsubv1.PubSubAccount{{ProjectId: "proj-a"}}, NextPageToken: "p2"}, nil
			}
			return &pubsubv1.ListAllAccountsResponse{Accounts: []*pubsubv1.PubSubAccount{{ProjectId: "proj-b"}}}, nil
		},
	})

	// Act
	var projects []string
	for a, err := range client.ListAllAccounts(context.Background(), "proj-a", true) {
		if err != nil {
			t.Fatalf("ListAllAccounts: %v", err)
		}
		projects = append(projects, a.ProjectId)
	}

	// Assert
	if len(projects) != 2 || projects[0] != "proj-a" || projects[1] != "proj-b" {
		t.Fatalf("projects = %v, want [proj-a proj-b]", projects)
	}
	if len(seen) != 2 {
		t.Fatalf("server calls = %d, want 2", len(seen))
	}
	if seen[0].ProjectId != "proj-a" || !seen[0].SuspendedOnly {
		t.Fatalf("first request = %v, want the filters passed through", seen[0])
	}
}

func TestSuspendAccount_SendsProjectAndReason(t *testing.T) {
	// Arrange
	var got *pubsubv1.SuspendAccountRequest
	client := newTestClient(t, &mockServer{
		suspend: func(r *pubsubv1.SuspendAccountRequest) (*pubsubv1.PubSubAccount, error) {
			got = r
			return &pubsubv1.PubSubAccount{ProjectId: r.ProjectId, Suspended: true, SuspendReason: r.Reason}, nil
		},
	})

	// Act
	acct, err := client.SuspendAccount(context.Background(), "proj-a", "abuse report #7")

	// Assert
	if err != nil {
		t.Fatalf("SuspendAccount: %v", err)
	}
	if got.ProjectId != "proj-a" || got.Reason != "abuse report #7" {
		t.Fatalf("request = %v", got)
	}
	if !acct.GetSuspended() {
		t.Fatalf("returned account not suspended: %v", acct)
	}
}

func TestResumeAccount_SendsProjectID(t *testing.T) {
	// Arrange
	var got *pubsubv1.ResumeAccountRequest
	client := newTestClient(t, &mockServer{
		resume: func(r *pubsubv1.ResumeAccountRequest) (*pubsubv1.PubSubAccount, error) {
			got = r
			return &pubsubv1.PubSubAccount{ProjectId: r.ProjectId}, nil
		},
	})

	// Act
	acct, err := client.ResumeAccount(context.Background(), "proj-a")

	// Assert
	if err != nil {
		t.Fatalf("ResumeAccount: %v", err)
	}
	if got.ProjectId != "proj-a" || acct.GetProjectId() != "proj-a" {
		t.Fatalf("request = %v, response = %v", got, acct)
	}
}
