package domains_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

type fakeAdmin struct {
	routingv1.UnimplementedRoutingPlatformAdminServiceServer

	domains      []*routingv1.CustomDomain
	blocked      []*routingv1.BlockedHostname
	forceErr     error
	gotList      *routingv1.ListAllCustomDomainsRequest
	gotForce     *routingv1.ForceReleaseCustomDomainRequest
	gotBlock     *routingv1.BlockHostnameRequest
	gotUnblock   *routingv1.UnblockHostnameRequest
	forceCalls   int
	unblockCalls int
}

func (f *fakeAdmin) ListAllCustomDomains(_ context.Context, r *routingv1.ListAllCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
	f.gotList = r
	return &routingv1.ListCustomDomainsResponse{CustomDomains: f.domains}, nil
}

func (f *fakeAdmin) ForceReleaseCustomDomain(_ context.Context, r *routingv1.ForceReleaseCustomDomainRequest) (*routingv1.CustomDomain, error) {
	f.forceCalls++
	f.gotForce = r
	if f.forceErr != nil {
		return nil, f.forceErr
	}
	return &routingv1.CustomDomain{CustomDomainId: r.CustomDomainId, Hostname: "www.example.com", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, Reason: "Released"}}, nil
}

func (f *fakeAdmin) BlockHostname(_ context.Context, r *routingv1.BlockHostnameRequest) (*routingv1.BlockedHostname, error) {
	f.gotBlock = r
	return &routingv1.BlockedHostname{Hostname: r.Hostname, Reason: r.Reason}, nil
}

func (f *fakeAdmin) UnblockHostname(_ context.Context, r *routingv1.UnblockHostnameRequest) (*routingv1.UnblockHostnameResponse, error) {
	f.unblockCalls++
	f.gotUnblock = r
	return &routingv1.UnblockHostnameResponse{}, nil
}

func (f *fakeAdmin) ListBlockedHostnames(context.Context, *routingv1.ListBlockedHostnamesRequest) (*routingv1.ListBlockedHostnamesResponse, error) {
	return &routingv1.ListBlockedHostnamesResponse{BlockedHostnames: f.blocked}, nil
}

func TestList_PrintsDomainsAcrossProjectsWithOwner(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{domains: []*routingv1.CustomDomain{
		{CustomDomainId: "d1", ProjectId: "proj-a", Hostname: "www.example.com", Target: &routingv1.CustomDomain_ApplicationId{ApplicationId: "app-1"}, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
		{CustomDomainId: "d2", ProjectId: "proj-b", Hostname: "shop.example.org", Target: &routingv1.CustomDomain_ApplicationId{ApplicationId: "app-2"}, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "PendingDNS"}},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{"ID", "PROJECT_ID", "HOSTNAME", "STATUS", "d1", "proj-a", "www.example.com", "Active", "proj-b", "PendingDNS"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestList_PassesFiltersToTheServer(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "list", "--hostname", "www.example.com", "--project", "proj-a", "--state", "active")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotList
	if got.Hostname != "www.example.com" || got.ProjectId != "proj-a" || got.State != "ACTIVE" {
		t.Errorf("request = %v, want hostname/project/state passed through", got)
	}
}

func TestList_RejectsUnknownState(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "domains", "list", "--state", "bogus")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "PENDING_DNS") {
		t.Fatalf("err = %v, want an error naming the valid states", err)
	}
}

func TestForceRelease_SendsDomainAndReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "force-release", "--domain", "d1", "--reason", "phishing report #42", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotForce.CustomDomainId != "d1" || admin.gotForce.Reason != "phishing report #42" {
		t.Errorf("request = %v", admin.gotForce)
	}
	if !strings.Contains(stdout.String(), "www.example.com") {
		t.Errorf("output = %q, want the released hostname", stdout.String())
	}
}

func TestForceRelease_RequiresAReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "force-release", "--domain", "d1", "--yes")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error for a missing --reason, got nil")
	}
	if admin.forceCalls != 0 {
		t.Errorf("server was called %d times, want 0", admin.forceCalls)
	}
}

func TestForceRelease_PropagatesServerError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{forceErr: status.Error(codes.NotFound, "no such domain")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "force-release", "--domain", "d1", "--reason", "x", "--yes")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestBlocklistAdd_SendsHostnameAndReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "blocklist", "add", "--hostname", "evil.example.com", "--reason", "abuse")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotBlock.Hostname != "evil.example.com" || admin.gotBlock.Reason != "abuse" {
		t.Errorf("request = %v", admin.gotBlock)
	}
}

func TestBlocklistRemove_SendsHostname(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "blocklist", "remove", "--hostname", "evil.example.com", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotUnblock.Hostname != "evil.example.com" {
		t.Errorf("request = %v", admin.gotUnblock)
	}
}

func TestBlocklistList_PrintsBlockedHostnames(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{blocked: []*routingv1.BlockedHostname{{Hostname: "evil.example.com", Reason: "abuse"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "domains", "blocklist", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{"HOSTNAME", "REASON", "evil.example.com", "abuse"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}
