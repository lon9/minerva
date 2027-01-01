package devcluster

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/services/routing"
)

// An IAM-mode Application with a custom domain, on the real data path
// (ADR-0122 Risks): the ForwardAuth hop follows the Application's status.route
// onto the custom hostname, so a request without a token is refused there too,
// the ACME challenge is not stopped by it, and the app never sees Authorization.
// workload-auth is a stub; everything else is real.
func TestCustomDomain_ApplicationKeepsIAMAuthOnTheCustomHostname(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	stack := c.newDomainStack(ctx, t)
	auth := newAuthStub(t)
	projectID, environmentID := c.environmentIDs(ctx, t)
	app := c.deployWebAppWithAccess(ctx, t, projectID, environmentID, "iam", paasv1beta1.ApplicationAuthIAM, auth.addr)
	hostname := customHostname("iam")
	bearer := http.Header{"Authorization": []string{authStubBearer}}

	// Arrange: the default hostname already enforces IAM before any domain exists.
	reference := c.eventuallyOK(ctx, t, app.DefaultHost, bearer)
	require.Equal(t, app.Body, reference.Body)

	// Act: claim, verify and realize the custom domain.
	created, err := stack.service.CreateCustomDomain(ctx, routing.CreateInput{
		ProjectID: app.ProjectID, EnvironmentID: app.EnvironmentID,
		Target: routing.Target{Kind: routingrepo.TargetKindApplication, ID: app.ID}, Hostname: hostname,
	})
	require.NoError(t, err)
	stack.publish(created)
	stack.waitState(ctx, t, app.ProjectID, created.ID, routing.StateActive)

	// Assert: the certificate was issued over HTTP-01 on an IAM Application, and
	// the challenge never reached the auth hop.
	require.False(t, auth.sawContaining("acme-challenge"), "ACME challenge went through ForwardAuth")

	// Assert: with a token the custom hostname serves what the default one
	// serves; without one the auth hop refuses it.
	served := c.eventuallyOK(ctx, t, hostname, bearer)
	require.True(t, issuedByPebble(served.Issuer), "certificate issuer %q", served.Issuer)
	require.Equal(t, reference.Body, served.Body)
	denied, err := c.get(ctx, t, hostname, false)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, denied.Status, "IAM auth must not be bypassed on the custom hostname")
	require.True(t, auth.sawContaining(hostname), "the custom hostname's request never reached ForwardAuth")
}
