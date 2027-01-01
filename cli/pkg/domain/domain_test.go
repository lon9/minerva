package domain_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

type fakeRoutingServer struct {
	routingv1.UnimplementedRoutingServiceServer

	created  *routingv1.CreateCustomDomainRequest
	got      *routingv1.GetCustomDomainRequest
	listed   *routingv1.ListCustomDomainsRequest
	verified *routingv1.VerifyCustomDomainRequest
	deleted  *routingv1.DeleteCustomDomainRequest
	domain   *routingv1.CustomDomain
	getErr   error
}

func sampleDomain() *routingv1.CustomDomain {
	return &routingv1.CustomDomain{
		CustomDomainId: "dom-1", ProjectId: "p-1", EnvironmentId: "env-1", Target: &routingv1.CustomDomain_ApplicationId{ApplicationId: "app-1"},
		Hostname: "www.example.com",
		Status:   &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "PendingDNS"},
		DnsRecords: []*routingv1.DnsRecord{
			{Type: "TXT", Name: "_minerva-challenge.www.example.com", Value: "minerva-verification=tok"},
			{Type: "CNAME", Name: "www.example.com", Value: "routing-probe.apps.example.net"},
		},
		LastCheck: &routingv1.DomainCheck{TxtOk: true, TargetOk: false, CaaWarning: true},
	}
}

func (f *fakeRoutingServer) CreateCustomDomain(_ context.Context, req *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	f.created = req
	return sampleDomain(), nil
}

func (f *fakeRoutingServer) GetCustomDomain(_ context.Context, req *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error) {
	f.got = req
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.domain != nil {
		return f.domain, nil
	}
	return sampleDomain(), nil
}

func (f *fakeRoutingServer) ListCustomDomains(_ context.Context, req *routingv1.ListCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
	f.listed = req
	active := sampleDomain()
	active.Status = &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}
	active.CertificateExpireTime = timestamppb.New(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))
	return &routingv1.ListCustomDomainsResponse{CustomDomains: []*routingv1.CustomDomain{active}}, nil
}

func (f *fakeRoutingServer) VerifyCustomDomain(_ context.Context, req *routingv1.VerifyCustomDomainRequest) (*routingv1.CustomDomain, error) {
	f.verified = req
	return sampleDomain(), nil
}

func (f *fakeRoutingServer) DeleteCustomDomain(_ context.Context, req *routingv1.DeleteCustomDomainRequest) (*routingv1.DeleteCustomDomainResponse, error) {
	f.deleted = req
	return &routingv1.DeleteCustomDomainResponse{CustomDomain: &routingv1.CustomDomain{CustomDomainId: req.CustomDomainId}}, nil
}

func TestDomainsAdd_ClaimsTheHostnameAndTellsTheOwnerWhichRecordsToPublish(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "add", "www.example.com",
		"--project", "p-1", "--environment", "env-1", "--application", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.ProjectId != "p-1" || got.EnvironmentId != "env-1" || got.GetApplicationId() != "app-1" || got.Hostname != "www.example.com" {
		t.Fatalf("CreateCustomDomain got %+v", got)
	}
	out := stdout.String()
	for _, want := range []string{"dom-1", "TXT", "_minerva-challenge.www.example.com", "minerva-verification=tok", "CNAME", "routing-probe.apps.example.net"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestDomainsAdd_AcceptsTheApplicationByName(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "add", "www.example.com",
		"--project", "p-1", "--environment", "env-1", "--application", "web")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if got := fake.created.GetApplicationId(); got != "app-1" {
		t.Fatalf("application_id = %q, want the id app-1 resolved from the name", got)
	}
}

func TestDomainsAdd_AcceptsTheFunctionByNameOrID(t *testing.T) {
	for _, ref := range []string{"hello", "fn-1"} {
		// Arrange
		fake := &fakeRoutingServer{}
		f, stdout := newTestFactory(t, fake)

		// Act
		err := execDomainCommand(t, f, stdout, "domains", "add", "www.example.com",
			"--project", "p-1", "--environment", "env-1", "--function", ref)

		// Assert
		if err != nil {
			t.Fatalf("exec --function %s: %v\noutput:\n%s", ref, err, stdout.String())
		}
		if got := fake.created.GetFunctionId(); got != "fn-1" {
			t.Errorf("--function %s: function_id = %q, want fn-1", ref, got)
		}
	}
}

func TestDomainsGet_ShowsStateLastCheckAndRecordsToPublish(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "get", "dom-1", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.got.GetProjectId() != "p-1" || fake.got.GetCustomDomainId() != "dom-1" {
		t.Errorf("GetCustomDomain got %+v", fake.got)
	}
	out := stdout.String()
	for _, want := range []string{"www.example.com", "PendingDNS", "_minerva-challenge.www.example.com", "TXT record: ok", "routing target: not pointing at the platform", "CAA"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestDomainsGet_JSONOutputIsOnlyTheResource(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeRoutingServer{})

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "get", "dom-1", "--project", "p-1", "-o", "json")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if out := strings.TrimSpace(stdout.String()); !strings.HasPrefix(out, "{") || !strings.HasSuffix(out, "}") {
		t.Errorf("json output is not a bare JSON document:\n%s", out)
	}
}

func TestDomainsList_FiltersAndShowsStateAndCertificateExpiry(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "list", "--project", "p-1", "--environment", "env-1", "--application", "app-1", "--hostname", "www.example.com")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.listed.GetProjectId() != "p-1" || fake.listed.GetEnvironmentId() != "env-1" || fake.listed.GetApplicationId() != "app-1" || fake.listed.GetHostname() != "www.example.com" {
		t.Errorf("ListCustomDomains got %+v", fake.listed)
	}
	out := stdout.String()
	for _, want := range []string{"HOSTNAME", "www.example.com", "Active", "2027-01-02T03:04:05Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestDomainsVerify_ChecksNowAndReportsTheResult(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "verify", "dom-1", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.verified.GetProjectId() != "p-1" || fake.verified.GetCustomDomainId() != "dom-1" {
		t.Errorf("VerifyCustomDomain got %+v", fake.verified)
	}
	if !strings.Contains(stdout.String(), "PendingDNS") {
		t.Errorf("output lacks the state:\n%s", stdout.String())
	}
}

// cmdutil.Confirm skips the prompt without a terminal (design doc 7 章), so a
// scripted `domains delete` goes through; --yes does the same on a terminal.
func TestDomainsDelete_DeletesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "delete", "dom-1", "--project", "p-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.deleted.GetProjectId() != "p-1" || fake.deleted.GetCustomDomainId() != "dom-1" {
		t.Errorf("DeleteCustomDomain got %+v", fake.deleted)
	}
	if !strings.Contains(stdout.String(), "Deleted custom domain dom-1") {
		t.Errorf("output = %q", stdout.String())
	}
}

func TestDomainsDelete_AcceptsYes(t *testing.T) {
	// Arrange
	fake := &fakeRoutingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "delete", "dom-1", "--project", "p-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.deleted == nil {
		t.Error("DeleteCustomDomain was not called")
	}
}

func TestDomainsGet_MapsServerErrorsToFriendlyMessages(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeRoutingServer{getErr: status.Error(codes.NotFound, "custom domain not found")})

	// Act
	err := execDomainCommand(t, f, stdout, "domains", "get", "nope", "--project", "p-1")

	// Assert
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "not found") {
		t.Errorf("error = %v, want a not-found message", err)
	}
}
