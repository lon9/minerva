package devcluster

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/sdk/go/routing"
)

const (
	kindCustomDomainZone = "custom-e2e.test"
	// routing.sh publishes the TXT/A into dev-dns (reload within seconds); routing-admin then
	// re-checks every few seconds, and the domain settles in about 1.5 minutes.
	kindCustomDomainVerifiedWait = 5 * time.Minute
	kindCustomDomainPoll         = 3 * time.Second
	kindChallengeValuePrefix     = "minerva-verification="
	kindRoutingScript            = "../../deploy/dev/cluster/routing.sh"
)

// TestCustomDomainOnKindStack_VerifiedHostnameIsRealizedAndReleasedOnDelete drives the real
// Gateway, routing-admin and routing-controller of the Kind stack through the SDK. DNS ownership
// is the only fake: routing.sh publishes the TXT the claim asked for into dev-dns. Serving HTTPS on
// the hostname needs a deployed Application and is covered by the Pebble tests (custom_domain_test.go).
func TestCustomDomainOnKindStack_VerifiedHostnameIsRealizedAndReleasedOnDelete(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skipf("kubectl is required to publish the verification TXT: %v", err)
	}
	projectID := s.newProject(ctx, t)
	for _, name := range []string{"application", "routing"} {
		_, err := s.api.Project.EnableService(ctx, projectID, name)
		require.NoError(t, err)
	}
	environment, err := s.api.Project.CreateEnvironment(connecttest.WithRequest(t, ctx, &projectv1.CreateEnvironmentRequest{ProjectId: projectID, Name: "dev"}))
	require.NoError(t, err)
	var app *applicationv1.Application
	require.Eventually(t, func() bool {
		var err error
		app, err = s.api.Application.CreateApplication(connecttest.WithRequest(t, ctx, &applicationv1.CreateApplicationRequest{
			ProjectId: projectID, EnvironmentId: environment.EnvironmentId, DisplayName: "shop", Name: "shop",
			AccessAuth: applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC,
		}))
		if status.Code(err) == codes.FailedPrecondition {
			return false
		}
		require.NoError(t, err)
		return true
	}, serviceEnabledWait, pubsubPoll, "application never became enabled on project %s", projectID)
	hostname := fmt.Sprintf("kind-%d.%s", time.Now().UnixNano()%1_000_000, kindCustomDomainZone)

	// Act: claim the hostname, then publish the records the claim was given.
	var created *routingv1.CustomDomain
	require.Eventually(t, func() bool {
		var err error
		created, err = s.api.Routing.CreateCustomDomain(connecttest.WithRequest(t, ctx, &routingv1.CreateCustomDomainRequest{
			ProjectId: projectID, EnvironmentId: environment.EnvironmentId, Hostname: hostname,
			Target: &routingv1.CreateCustomDomainRequest_ApplicationId{ApplicationId: app.ApplicationId},
		}))
		if status.Code(err) == codes.FailedPrecondition || status.Code(err) == codes.PermissionDenied {
			return false
		}
		require.NoError(t, err)
		return true
	}, serviceEnabledWait, pubsubPoll, "routing never became usable on project %s", projectID)
	t.Cleanup(func() {
		_, _ = s.api.Routing.DeleteCustomDomain(context.Background(), projectID, created.CustomDomainId)
	})
	require.Equal(t, "PendingDNS", created.GetStatus().GetReason())
	publishVerificationTXT(t, hostname, kindChallengeToken(t, created))

	// Assert: DNS verification passes and the claim is realized as a CustomDomain CRD. The domain
	// stays PROVISIONING because this Application has no Release, so no route is published
	// (RouteReady=TargetNotReady); ACTIVE needs a deployed Application.
	var got *routingv1.CustomDomain
	require.Eventually(t, func() bool {
		var err error
		got, err = s.api.Routing.GetCustomDomain(ctx, projectID, created.CustomDomainId)
		require.NoError(t, err)
		require.NotEqual(t, "Failed", got.GetStatus().GetReason(), "failure=%s", got.GetStatus().GetMessage())
		return got.GetStatus().GetReason() == "Provisioning"
	}, kindCustomDomainVerifiedWait, kindCustomDomainPoll, "custom domain %s never became PROVISIONING: state=%s reason=%q last_check=%v", hostname, got.GetStatus().GetReason(), got.GetStatus().GetMessage(), got.GetLastCheck())
	require.True(t, got.LastCheck.GetTxtOk() && got.LastCheck.GetTargetOk(), "last_check=%v", got.LastCheck)

	// Act + Assert: deleting the claim removes it from the Project's list.
	_, err = s.api.Routing.DeleteCustomDomain(ctx, projectID, created.CustomDomainId)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		for d, err := range s.api.Routing.ListCustomDomains(ctx, projectID, routing.DomainFilter{}) {
			require.NoError(t, err)
			if d.CustomDomainId == created.CustomDomainId {
				return false
			}
		}
		return true
	}, time.Minute, kindCustomDomainPoll, "custom domain %s is still listed after delete", hostname)
}

// kindChallengeToken extracts the ownership token from the claim's TXT record.
func kindChallengeToken(t *testing.T, d *routingv1.CustomDomain) string {
	t.Helper()
	for _, r := range d.DnsRecords {
		if r.Type == "TXT" && strings.HasPrefix(r.Value, kindChallengeValuePrefix) {
			return strings.TrimPrefix(r.Value, kindChallengeValuePrefix)
		}
	}
	t.Fatalf("the claim carries no %q TXT record: %v", kindChallengeValuePrefix, d.DnsRecords)
	return ""
}

// publishVerificationTXT stands in for the hostname's owner via the stack's dev-dns.
func publishVerificationTXT(t *testing.T, hostname, token string) {
	t.Helper()
	out, err := exec.Command("bash", kindRoutingScript, "dns-txt", hostname, token).CombinedOutput()
	require.NoError(t, err, "routing.sh dns-txt: %s", out)
}
