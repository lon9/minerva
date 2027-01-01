package routing_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/sdk/go/routing"
)

type mockRoutingServer struct {
	routingv1.UnimplementedRoutingServiceServer
	create func(context.Context, *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error)
	get    func(context.Context, *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error)
	list   func(context.Context, *routingv1.ListCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error)
	verify func(context.Context, *routingv1.VerifyCustomDomainRequest) (*routingv1.CustomDomain, error)
	delete func(context.Context, *routingv1.DeleteCustomDomainRequest) (*routingv1.CustomDomain, error)
}

func (m *mockRoutingServer) CreateCustomDomain(ctx context.Context, r *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return m.create(ctx, r)
}

func (m *mockRoutingServer) GetCustomDomain(ctx context.Context, r *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return m.get(ctx, r)
}

func (m *mockRoutingServer) ListCustomDomains(ctx context.Context, r *routingv1.ListCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
	return m.list(ctx, r)
}

func (m *mockRoutingServer) VerifyCustomDomain(ctx context.Context, r *routingv1.VerifyCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return m.verify(ctx, r)
}

func (m *mockRoutingServer) DeleteCustomDomain(ctx context.Context, r *routingv1.DeleteCustomDomainRequest) (*routingv1.DeleteCustomDomainResponse, error) {
	out, err := m.delete(ctx, r)
	if err != nil {
		return nil, err
	}
	return &routingv1.DeleteCustomDomainResponse{CustomDomain: out}, nil
}

func TestCreateCustomDomain_SendsRequestAndReturnsTheDomainWithItsDNSRecords(t *testing.T) {
	// Arrange
	var got *routingv1.CreateCustomDomainRequest
	client := newTestClient(t, &mockRoutingServer{
		create: func(_ context.Context, r *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error) {
			got = r
			return &routingv1.CustomDomain{
				CustomDomainId: "d1", Hostname: r.Hostname,
				DnsRecords: []*routingv1.DnsRecord{{Type: "TXT", Name: "_minerva-challenge." + r.Hostname, Value: "minerva-verification=tok"}},
			}, nil
		},
	})
	req := &routingv1.CreateCustomDomainRequest{ProjectId: "p1", EnvironmentId: "e1", Target: &routingv1.CreateCustomDomainRequest_ApplicationId{ApplicationId: "a1"}, Hostname: "www.example.com"}

	// Act
	d, err := client.CreateCustomDomain(context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("CreateCustomDomain: %v", err)
	}
	if got.GetProjectId() != "p1" || got.GetEnvironmentId() != "e1" || got.GetApplicationId() != "a1" || got.GetHostname() != "www.example.com" {
		t.Errorf("server saw %v, want the request unchanged", got)
	}
	if d.GetCustomDomainId() != "d1" || len(d.GetDnsRecords()) != 1 || d.GetDnsRecords()[0].GetType() != "TXT" {
		t.Errorf("domain = %v", d)
	}
}

func TestGetVerifyAndDeleteCustomDomain_AddressTheDomainByProjectAndID(t *testing.T) {
	// Arrange
	var calls []string
	record := func(op string, project, domain string) (*routingv1.CustomDomain, error) {
		calls = append(calls, op+":"+project+"/"+domain)
		return &routingv1.CustomDomain{CustomDomainId: domain}, nil
	}
	client := newTestClient(t, &mockRoutingServer{
		get: func(_ context.Context, r *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error) {
			return record("get", r.ProjectId, r.CustomDomainId)
		},
		verify: func(_ context.Context, r *routingv1.VerifyCustomDomainRequest) (*routingv1.CustomDomain, error) {
			return record("verify", r.ProjectId, r.CustomDomainId)
		},
		delete: func(_ context.Context, r *routingv1.DeleteCustomDomainRequest) (*routingv1.CustomDomain, error) {
			return record("delete", r.ProjectId, r.CustomDomainId)
		},
	})
	ctx := context.Background()

	// Act
	_, errGet := client.GetCustomDomain(ctx, "p1", "d1")
	_, errVerify := client.VerifyCustomDomain(ctx, "p1", "d1")
	_, errDelete := client.DeleteCustomDomain(ctx, "p1", "d1")

	// Assert
	for _, err := range []error{errGet, errVerify, errDelete} {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	want := []string{"get:p1/d1", "verify:p1/d1", "delete:p1/d1"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("calls[%d] = %q, want %q", i, calls[i], want[i])
		}
	}
}

func TestListCustomDomains_FollowsPageTokensAndPassesTheFilters(t *testing.T) {
	// Arrange
	var seen []*routingv1.ListCustomDomainsRequest
	client := newTestClient(t, &mockRoutingServer{
		list: func(_ context.Context, r *routingv1.ListCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
			seen = append(seen, r)
			if r.PageToken == "" {
				return &routingv1.ListCustomDomainsResponse{CustomDomains: []*routingv1.CustomDomain{{CustomDomainId: "d1"}}, NextPageToken: "t2"}, nil
			}
			return &routingv1.ListCustomDomainsResponse{CustomDomains: []*routingv1.CustomDomain{{CustomDomainId: "d2"}}}, nil
		},
	})

	// Act
	var ids []string
	for d, err := range client.ListCustomDomains(context.Background(), "p1", routing.DomainFilter{EnvironmentID: "e1", ApplicationID: "a1", Hostname: "www.example.com"}) {
		if err != nil {
			t.Fatalf("ListCustomDomains: %v", err)
		}
		ids = append(ids, d.GetCustomDomainId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "d1" || ids[1] != "d2" {
		t.Errorf("ids = %v, want [d1 d2]", ids)
	}
	if len(seen) != 2 {
		t.Fatalf("requests = %d, want 2", len(seen))
	}
	for _, r := range seen {
		if r.ProjectId != "p1" || r.EnvironmentId != "e1" || r.ApplicationId != "a1" || r.Hostname != "www.example.com" {
			t.Errorf("request %v lost a filter", r)
		}
	}
	if seen[1].PageToken != "t2" {
		t.Errorf("second page token = %q, want t2", seen[1].PageToken)
	}
}

func TestListCustomDomains_YieldsTheServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockRoutingServer{
		list: func(context.Context, *routingv1.ListCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no")
		},
	})

	// Act
	var gotErr error
	for _, err := range client.ListCustomDomains(context.Background(), "p1", routing.DomainFilter{}) {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.PermissionDenied {
		t.Errorf("error = %v, want PermissionDenied", gotErr)
	}
}
