package devcluster

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/services/routing"
)

// issuedByPebble reports whether the certificate's issuer is Pebble's CA
// (its common name starts with "Pebble Intermediate CA").
func issuedByPebble(issuerCommonName string) bool {
	return strings.HasPrefix(issuerCommonName, pebbleIssuerName)
}

// A custom domain goes from a claim to HTTPS on the real data path: DNS
// verification (the only fake), the CustomDomain CRD, cert-manager asking
// Pebble for a certificate over HTTP-01 through Traefik's acme-solver Ingress,
// and the IngressRoute routing-controller adds once the certificate is ready.
// Deleting the claim makes the hostname unreachable again.
func TestCustomDomain_ServesHTTPSWithAnIssuedCertificateUntilDeleted(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	stack := c.newDomainStack(ctx, t)
	app := c.deployWebApp(ctx, t, "shop")
	hostname := customHostname("shop")

	// Act: the owner claims the hostname and publishes the records they were given.
	created, err := stack.service.CreateCustomDomain(ctx, routing.CreateInput{
		ProjectID: app.ProjectID, EnvironmentID: app.EnvironmentID, Target: routing.Target{Kind: routingrepo.TargetKindApplication, ID: app.ID}, Hostname: hostname,
	})
	require.NoError(t, err)
	require.Equal(t, routing.StatePendingDNS, created.State)
	stack.publish(created)
	stack.waitState(ctx, t, app.ProjectID, created.ID, routing.StateActive)

	// Assert: the certificate is Pebble's, and the app answers on the custom hostname.
	served := c.eventuallyServes(ctx, t, hostname, app.Body)
	require.True(t, issuedByPebble(served.Issuer), "certificate issuer %q", served.Issuer)
	view, err := stack.service.GetCustomDomain(ctx, app.ProjectID, created.ID)
	require.NoError(t, err)
	require.NotNil(t, view.CertificateNotAfter, "the expiry is published to the claim")

	// Assert: plain HTTP on the custom hostname redirects to HTTPS (the
	// low-priority router), so the ACME path and the redirect coexist.
	plain, err := c.get(ctx, t, hostname, true)
	require.NoError(t, err)
	require.Equal(t, http.StatusMovedPermanently, plain.Status)
	require.Equal(t, "https://"+hostname+"/", plain.Location)

	// Assert: the default hostname keeps working beside the custom one, served
	// with the platform certificate rather than the domain's.
	def, err := c.get(ctx, t, app.DefaultHost, false)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, def.Status)
	require.Equal(t, app.Body, def.Body)
	require.False(t, issuedByPebble(def.Issuer), "default hostname issuer %q", def.Issuer)

	// Act: the owner deletes the domain.
	_, err = stack.service.DeleteCustomDomain(ctx, app.ProjectID, created.ID)
	require.NoError(t, err)
	stack.waitState(ctx, t, app.ProjectID, created.ID, routing.StateReleased)

	// Assert: everything routing-controller made is gone, and the hostname no
	// longer reaches the Application.
	key := types.NamespacedName{Namespace: app.Namespace, Name: routing.CustomDomainObjectName(created.ID)}
	c.requireGone(ctx, t, &paasv1beta1.CustomDomain{}, key)
	require.Eventually(t, func() bool {
		r, err := c.get(ctx, t, hostname, false)
		return err == nil && r.Body != app.Body && !issuedByPebble(r.Issuer)
	}, time.Minute, 2*time.Second, "the deleted hostname still serves the Application")

	// Assert: the default hostname is unaffected by the domain's removal.
	after, err := c.get(ctx, t, app.DefaultHost, false)
	require.NoError(t, err)
	require.Equal(t, app.Body, after.Body)
}

// A hostname changes hands without the platform's help once its holder stops
// proving ownership (ADR-0104 4.): while both owners' TXT records exist the
// holder keeps serving; when the holder's disappears, the other Project's
// claim takes the hostname over, and traffic and certificate follow it.
func TestCustomDomain_TakesOverAHostnameWhenTheHoldersOwnershipRecordDisappears(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	stack := c.newDomainStack(ctx, t)
	holder := c.deployWebApp(ctx, t, "holder")
	claimant := c.deployWebApp(ctx, t, "claimant")
	hostname := customHostname("moved")

	// Arrange: the first Project holds the hostname and serves it.
	first, err := stack.service.CreateCustomDomain(ctx, routing.CreateInput{
		ProjectID: holder.ProjectID, EnvironmentID: holder.EnvironmentID, Target: routing.Target{Kind: routingrepo.TargetKindApplication, ID: holder.ID}, Hostname: hostname,
	})
	require.NoError(t, err)
	stack.publish(first)
	stack.waitState(ctx, t, holder.ProjectID, first.ID, routing.StateActive)
	c.eventuallyServes(ctx, t, hostname, holder.Body)

	// Act: another Project claims the same hostname and proves ownership too.
	second, err := stack.service.CreateCustomDomain(ctx, routing.CreateInput{
		ProjectID: claimant.ProjectID, EnvironmentID: claimant.EnvironmentID, Target: routing.Target{Kind: routingrepo.TargetKindApplication, ID: claimant.ID}, Hostname: hostname,
	})
	require.NoError(t, err)
	stack.publish(second)

	// Assert: with both TXT records present the holder keeps the hostname.
	require.Never(t, func() bool {
		require.NoError(t, stack.advance(ctx))
		v, err := stack.service.GetCustomDomain(ctx, claimant.ProjectID, second.ID)
		require.NoError(t, err)
		return v.State != routing.StatePendingDNS
	}, 15*time.Second, 3*time.Second, "the claimant must not displace a holder that still proves ownership")
	got, err := c.get(ctx, t, hostname, false)
	require.NoError(t, err)
	require.Equal(t, holder.Body, got.Body)

	// Act: the holder's ownership record is removed.
	stack.unpublishOwnership(first)
	stack.waitState(ctx, t, claimant.ProjectID, second.ID, routing.StateActive)

	// Assert: the hostname now serves the claimant's Application, and the
	// previous holder is released with its realization removed.
	c.eventuallyServes(ctx, t, hostname, claimant.Body)
	released, err := stack.service.GetCustomDomain(ctx, holder.ProjectID, first.ID)
	require.NoError(t, err)
	require.Equal(t, routing.StateReleased, released.State)
	c.requireGone(ctx, t, &paasv1beta1.CustomDomain{},
		types.NamespacedName{Namespace: holder.Namespace, Name: routing.CustomDomainObjectName(first.ID)})
}

// Deleting a Project releases its hostnames: OnProjectDeleted purges the
// claims, routing-controller removes the CRD's route and certificate, and the
// hostname stops answering. Another Project's domain is left alone.
func TestCustomDomain_ProjectDeletionReleasesItsHostnamesOnly(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	stack := c.newDomainStack(ctx, t)
	doomed := c.deployWebApp(ctx, t, "doomed")
	bystander := c.deployWebApp(ctx, t, "bystander")

	// Arrange: both Projects serve a custom domain.
	domains := map[string]routing.DomainView{}
	hosts := map[string]string{}
	for name, app := range map[string]webApp{"doomed": doomed, "bystander": bystander} {
		hosts[name] = customHostname(name)
		v, err := stack.service.CreateCustomDomain(ctx, routing.CreateInput{
			ProjectID: app.ProjectID, EnvironmentID: app.EnvironmentID, Target: routing.Target{Kind: routingrepo.TargetKindApplication, ID: app.ID}, Hostname: hosts[name],
		})
		require.NoError(t, err)
		stack.publish(v)
		domains[name] = v
	}
	for name, app := range map[string]webApp{"doomed": doomed, "bystander": bystander} {
		stack.waitState(ctx, t, app.ProjectID, domains[name].ID, routing.StateActive)
		c.eventuallyServes(ctx, t, hosts[name], app.Body)
	}

	// Act: the Project is deleted (the cascade calls OnProjectDeleted until it is DONE).
	require.Eventually(t, func() bool {
		remaining, err := stack.service.PurgeProject(ctx, doomed.ProjectID)
		require.NoError(t, err)
		return remaining == 0
	}, time.Minute, time.Second)
	stack.waitState(ctx, t, doomed.ProjectID, domains["doomed"].ID, routing.StateReleased)

	// Assert: the doomed hostname is released and stops answering...
	c.requireGone(ctx, t, &paasv1beta1.CustomDomain{},
		types.NamespacedName{Namespace: doomed.Namespace, Name: routing.CustomDomainObjectName(domains["doomed"].ID)})
	require.Eventually(t, func() bool {
		r, err := c.get(ctx, t, hosts["doomed"], false)
		return err == nil && r.Body != doomed.Body
	}, time.Minute, 2*time.Second, "the released hostname still serves the Application")

	// ...while the other Project's domain still serves and stays ACTIVE.
	c.eventuallyServes(ctx, t, hosts["bystander"], bystander.Body)
	other, err := stack.service.GetCustomDomain(ctx, bystander.ProjectID, domains["bystander"].ID)
	require.NoError(t, err)
	require.Equal(t, routing.StateActive, other.State)
}
