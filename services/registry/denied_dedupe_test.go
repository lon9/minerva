package registry

import (
	"context"
	"net/http"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/pkg/auditlog"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func TestDeniedDeduperAllowsFirstAndSuppressesRepeatWithinWindow(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: time.Unix(1000, 0)}
	d := newDeniedDeduper(time.Minute, 10, clock.Now)

	// Act / Assert
	if !d.Allow("k") {
		t.Fatal("first occurrence must be allowed")
	}
	clock.now = clock.now.Add(59 * time.Second)
	if d.Allow("k") {
		t.Fatal("repeat inside the window must be suppressed")
	}
	clock.now = clock.now.Add(2 * time.Second)
	if !d.Allow("k") {
		t.Fatal("occurrence after the window must be allowed again")
	}
}

func TestDeniedDeduperEvictsLeastRecentlyUsedAtCapacity(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: time.Unix(1000, 0)}
	d := newDeniedDeduper(time.Minute, 2, clock.Now)
	d.Allow("a")
	d.Allow("b")

	// Act: "c" evicts the oldest entry "a".
	d.Allow("c")

	// Assert
	if !d.Allow("a") {
		t.Fatal("evicted key must be allowed again")
	}
	if d.Len() > 2 {
		t.Fatalf("Len = %d, want <= capacity 2", d.Len())
	}
}

func TestTokenHandlerSuppressesRepeatedDeniedAuditWithinWindowAndCountsIt(t *testing.T) {
	// Arrange
	suppressed := 0
	clock := &fakeClock{now: time.Unix(1000, 0)}
	f := newHandlerFixtureWith(t, fakeAuthenticator{identity: userIdentity}, nil, func(c *TokenHandlerConfig) {
		c.DeniedDedupeNow = clock.Now
		c.OnDeniedSuppressed = func() { suppressed++ }
	})
	scopes := []string{repoScope("b", "push")}
	send := func() {
		f.handler.ServeHTTP(newRecorder(), tokenRequest(t, http.MethodGet, testService, scopes, "u", "p"))
	}

	// Act
	send()
	send()
	clock.now = clock.now.Add(DefaultDeniedDedupeWindow + time.Second)
	send()

	// Assert
	if len(f.audit.events) != 2 || suppressed != 1 {
		t.Fatalf("events = %d, suppressed = %d; want 2 events and 1 suppressed", len(f.audit.events), suppressed)
	}
}

func TestTokenHandlerDoesNotSuppressDeniedForDifferentActionsOrPrincipals(t *testing.T) {
	// Arrange
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, nil)

	// Act
	for _, scope := range []string{repoScope("b", "push"), repoScope("b", "pull"), repoScope("c", "push")} {
		f.handler.ServeHTTP(newRecorder(), tokenRequest(t, http.MethodGet, testService, []string{scope}, "u", "p"))
	}

	// Assert
	if len(f.audit.events) != 3 {
		t.Fatalf("events = %d, want 3 (different keys)", len(f.audit.events))
	}
}

func TestTokenHandlerNeverSuppressesSuccessEvents(t *testing.T) {
	// Arrange
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, map[[2]string]bool{
		{testProjectID, PermissionRepositoriesRead}: true,
	})

	// Act
	for range 3 {
		f.handler.ServeHTTP(newRecorder(), tokenRequest(t, http.MethodGet, testService, []string{repoScope("a", "pull")}, "u", "p"))
	}

	// Assert
	if len(f.audit.events) != 3 {
		t.Fatalf("events = %d, want 3", len(f.audit.events))
	}
	for _, e := range f.audit.events {
		if e.Outcome != auditlog.OutcomeSuccess {
			t.Fatalf("outcome = %v", e.Outcome)
		}
	}
}

func TestNewDeniedSuppressedCounterIncrementsWithoutPanicking(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")

	// Act
	NewDeniedSuppressedCounter(meter)()

	// Assert
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil || len(rm.ScopeMetrics) != 1 {
		t.Fatalf("collect = %v, scopes = %d", err, len(rm.ScopeMetrics))
	}
}
