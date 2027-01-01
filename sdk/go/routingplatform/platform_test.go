package routingplatform_test

import (
	"context"
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

type mockServer struct {
	routingv1.UnimplementedRoutingPlatformAdminServiceServer
	listAll      func(*routingv1.ListAllCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error)
	forceRelease func(*routingv1.ForceReleaseCustomDomainRequest) (*routingv1.CustomDomain, error)
	block        func(*routingv1.BlockHostnameRequest) (*routingv1.BlockedHostname, error)
	unblock      func(*routingv1.UnblockHostnameRequest) (*routingv1.UnblockHostnameResponse, error)
	listBlocked  func(*routingv1.ListBlockedHostnamesRequest) (*routingv1.ListBlockedHostnamesResponse, error)
}

func (m *mockServer) ListAllCustomDomains(_ context.Context, r *routingv1.ListAllCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
	return m.listAll(r)
}
func (m *mockServer) ForceReleaseCustomDomain(_ context.Context, r *routingv1.ForceReleaseCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return m.forceRelease(r)
}
func (m *mockServer) BlockHostname(_ context.Context, r *routingv1.BlockHostnameRequest) (*routingv1.BlockedHostname, error) {
	return m.block(r)
}
func (m *mockServer) UnblockHostname(_ context.Context, r *routingv1.UnblockHostnameRequest) (*routingv1.UnblockHostnameResponse, error) {
	return m.unblock(r)
}
func (m *mockServer) ListBlockedHostnames(_ context.Context, r *routingv1.ListBlockedHostnamesRequest) (*routingv1.ListBlockedHostnamesResponse, error) {
	return m.listBlocked(r)
}

func TestListAllCustomDomains_PassesFiltersAndFollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*routingv1.ListAllCustomDomainsRequest
	client := newTestClient(t, &mockServer{
		listAll: func(r *routingv1.ListAllCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
			seen = append(seen, r)
			if r.PageToken == "" {
				return &routingv1.ListCustomDomainsResponse{CustomDomains: []*routingv1.CustomDomain{{CustomDomainId: "d1"}}, NextPageToken: "p2"}, nil
			}
			return &routingv1.ListCustomDomainsResponse{CustomDomains: []*routingv1.CustomDomain{{CustomDomainId: "d2"}}}, nil
		},
	})

	// Act
	var ids []string
	for d, err := range client.ListAllCustomDomains(context.Background(), "www.example.com", "proj-1", "ACTIVE") {
		if err != nil {
			t.Fatalf("ListAllCustomDomains: %v", err)
		}
		ids = append(ids, d.CustomDomainId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "d1" || ids[1] != "d2" {
		t.Fatalf("ids = %v, want [d1 d2]", ids)
	}
	if len(seen) != 2 {
		t.Fatalf("server calls = %d, want 2", len(seen))
	}
	first := seen[0]
	if first.Hostname != "www.example.com" || first.ProjectId != "proj-1" || first.State != "ACTIVE" {
		t.Fatalf("first request = %v, want the filters passed through", first)
	}
}

func TestForceReleaseCustomDomain_SendsDomainAndReason(t *testing.T) {
	// Arrange
	var got *routingv1.ForceReleaseCustomDomainRequest
	client := newTestClient(t, &mockServer{
		forceRelease: func(r *routingv1.ForceReleaseCustomDomainRequest) (*routingv1.CustomDomain, error) {
			got = r
			return &routingv1.CustomDomain{CustomDomainId: r.CustomDomainId, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, Reason: "Released"}}, nil
		},
	})

	// Act
	d, err := client.ForceReleaseCustomDomain(context.Background(), "d1", "phishing report #42")

	// Assert
	if err != nil {
		t.Fatalf("ForceReleaseCustomDomain: %v", err)
	}
	if got.CustomDomainId != "d1" || got.Reason != "phishing report #42" {
		t.Fatalf("request = %v", got)
	}
	if d.GetStatus().GetReason() != "Released" {
		t.Fatalf("state = %v, want Released", d.GetStatus())
	}
}

func TestBlockAndUnblockHostname_SendHostname(t *testing.T) {
	// Arrange
	var blocked *routingv1.BlockHostnameRequest
	var unblocked *routingv1.UnblockHostnameRequest
	client := newTestClient(t, &mockServer{
		block: func(r *routingv1.BlockHostnameRequest) (*routingv1.BlockedHostname, error) {
			blocked = r
			return &routingv1.BlockedHostname{Hostname: r.Hostname, Reason: r.Reason}, nil
		},
		unblock: func(r *routingv1.UnblockHostnameRequest) (*routingv1.UnblockHostnameResponse, error) {
			unblocked = r
			return &routingv1.UnblockHostnameResponse{}, nil
		},
	})

	// Act
	b, blockErr := client.BlockHostname(context.Background(), "evil.example.com", "abuse")
	unblockErr := client.UnblockHostname(context.Background(), "evil.example.com")

	// Assert
	if blockErr != nil || unblockErr != nil {
		t.Fatalf("block err = %v, unblock err = %v", blockErr, unblockErr)
	}
	if blocked.Hostname != "evil.example.com" || blocked.Reason != "abuse" || b.Hostname != "evil.example.com" {
		t.Fatalf("block request = %v, response = %v", blocked, b)
	}
	if unblocked.Hostname != "evil.example.com" {
		t.Fatalf("unblock request = %v", unblocked)
	}
}

func TestListBlockedHostnames_FollowsPageTokens(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{
		listBlocked: func(r *routingv1.ListBlockedHostnamesRequest) (*routingv1.ListBlockedHostnamesResponse, error) {
			if r.PageToken == "" {
				return &routingv1.ListBlockedHostnamesResponse{BlockedHostnames: []*routingv1.BlockedHostname{{Hostname: "a.example.com"}}, NextPageToken: "p2"}, nil
			}
			return &routingv1.ListBlockedHostnamesResponse{BlockedHostnames: []*routingv1.BlockedHostname{{Hostname: "b.example.com"}}}, nil
		},
	})

	// Act
	var hosts []string
	for b, err := range client.ListBlockedHostnames(context.Background()) {
		if err != nil {
			t.Fatalf("ListBlockedHostnames: %v", err)
		}
		hosts = append(hosts, b.Hostname)
	}

	// Assert
	if len(hosts) != 2 || hosts[0] != "a.example.com" || hosts[1] != "b.example.com" {
		t.Fatalf("hosts = %v", hosts)
	}
}
