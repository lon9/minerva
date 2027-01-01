package devcluster

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

const (
	kindTraefikNS      = "traefik"
	kindTraefikSvc     = "traefik"
	kindTraefikTLSPort = 443
	kindServeWait      = 3 * time.Minute
)

// TestFunctionCustomDomainOnKindStack_VerifiedHostnameServesTheFunctionOverHTTPS drives ADR-0112 on
// the real Kind stack: a deployed Function is claimed under a custom hostname, the ownership TXT is
// published into dev-dns, and the domain turns ACTIVE with a certificate from the Pebble issuer.
// The Function then answers over TLS on that Host through the tenant Traefik.
func TestFunctionCustomDomainOnKindStack_VerifiedHostnameServesTheFunctionOverHTTPS(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	d := deployHelloFunction(ctx, t, s)
	_, err := s.api.Project.EnableService(ctx, d.projectID, "routing")
	require.NoError(t, err)
	hostname, _ := claimFunctionDomainUntilActive(ctx, t, s, d)

	traefik := portForwardService(t, kindTraefikNS, kindTraefikSvc, kindTraefikTLSPort)
	require.Eventually(t, func() bool {
		body, code := httpsGetVia(ctx, traefik, hostname)
		return code == http.StatusOK && strings.Contains(body, "hello from kind e2e")
	}, kindServeWait, functionPoll, "the Function never answered over TLS on %s", hostname)
}

// claimFunctionDomainUntilActive claims a fresh hostname for the Function, publishes the ownership
// TXT into dev-dns and waits until the domain is ACTIVE. The claim is deleted on cleanup.
func claimFunctionDomainUntilActive(ctx context.Context, t *testing.T, s *pubsubStack, d kindHelloFunction) (string, *routingv1.CustomDomain) {
	t.Helper()
	hostname := fmt.Sprintf("fn-%d.%s", time.Now().UnixNano()%1_000_000, kindCustomDomainZone)

	// Act: claim the hostname for the Function, then publish the records the claim was given.
	var created *routingv1.CustomDomain
	require.Eventually(t, func() bool {
		var err error
		created, err = s.api.Routing.CreateCustomDomain(connecttest.WithRequest(t, ctx, &routingv1.CreateCustomDomainRequest{
			ProjectId: d.projectID, EnvironmentId: d.environment.EnvironmentId, Hostname: hostname,
			Target: &routingv1.CreateCustomDomainRequest_FunctionId{FunctionId: d.function.FunctionId},
		}))
		if status.Code(err) == codes.FailedPrecondition || status.Code(err) == codes.PermissionDenied {
			return false
		}
		require.NoError(t, err)
		return true
	}, serviceEnabledWait, pubsubPoll, "routing never became usable on project %s", d.projectID)
	t.Cleanup(func() {
		_, _ = s.api.Routing.DeleteCustomDomain(context.Background(), d.projectID, created.CustomDomainId)
	})
	publishVerificationTXT(t, hostname, kindChallengeToken(t, created))

	// Assert: verification, route and certificate all settle.
	var got *routingv1.CustomDomain
	require.Eventually(t, func() bool {
		var err error
		got, err = s.api.Routing.GetCustomDomain(ctx, d.projectID, created.CustomDomainId)
		require.NoError(t, err)
		require.NotEqual(t, "Failed", got.GetStatus().GetReason(), "failure=%s", got.GetStatus().GetMessage())
		return got.GetStatus().GetReason() == "Active"
	}, kindCustomDomainVerifiedWait, kindCustomDomainPoll, "custom domain %s never became ACTIVE: state=%s reason=%q last_check=%v", hostname, got.GetStatus().GetReason(), got.GetStatus().GetMessage(), got.GetLastCheck())
	return hostname, created
}

// httpsGetVia dials addr but sends hostname as SNI and Host. The certificate comes from Pebble,
// whose CA the test does not trust, so verification is skipped; the Host routing is what is checked.
func httpsGetVia(ctx context.Context, addr, hostname string) (string, int) {
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{ServerName: hostname, InsecureSkipVerify: true}, //nolint:gosec // test-only Pebble CA
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+hostname+"/", nil)
	if err != nil {
		return "", 0
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body), resp.StatusCode
}
