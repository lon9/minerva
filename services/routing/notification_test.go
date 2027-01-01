package routing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/platformevents"
)

type captureEvents struct{ events []platformevents.Event }

func (c *captureEvents) Record(_ context.Context, e platformevents.Event) {
	c.events = append(c.events, e)
}

func verifyWithNotifier(t *testing.T, d routingrepo.CustomDomain, r Resolver) []platformevents.Event {
	t.Helper()
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{d}
	rec := &captureEvents{}
	v := newVerifier(store, &fakeRealizer{}, r)
	v.Notifications = rec
	d.ProjectID = "project-1"
	store.due = []routingrepo.CustomDomain{d}
	_, err := v.RunOnce(context.Background())
	require.NoError(t, err)
	return rec.events
}

func TestVerifier_NotifiesTheProjectWhenAServedDomainsDNSDisappears(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	d.State = "ACTIVE"

	events := verifyWithNotifier(t, d, resolverFor())

	require.Len(t, events, 1)
	e := events[0]
	require.Equal(t, "custom_domain.dns_misconfigured", e.EventType)
	require.Equal(t, platformevents.ScopeProject, e.Scope)
	require.Equal(t, platformevents.SeverityWarning, e.Severity)
	require.Equal(t, "project-1", e.ProjectID)
	require.JSONEq(t, `{"custom_domain_id":"d1","hostname":"www.example.com"}`, e.Payload)
}

func TestVerifier_DoesNotRepeatTheNotificationWhileTheDomainStaysMisconfigured(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	d.State = "DNS_MISCONFIGURED"

	events := verifyWithNotifier(t, d, resolverFor())

	require.Empty(t, events)
}

func TestVerifier_DoesNotNotifyForHealthyOrPendingDomains(t *testing.T) {
	active := pendingDomain("d1", "www.example.com")
	active.State = "ACTIVE"
	pending := pendingDomain("d2", "www.example.org")

	require.Empty(t, verifyWithNotifier(t, active, resolverFor(active)))
	require.Empty(t, verifyWithNotifier(t, pending, resolverFor()))
}
