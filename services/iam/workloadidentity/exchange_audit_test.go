package workloadidentity

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
)

const auditScope = "00000000-0000-0000-0000-000000000000"

func newAuditedExchange(t *testing.T, bindings map[string]Binding, ex *fakeAssertionExchanger) (*ExchangeService, string, *auditlogtest.Recorder) {
	t.Helper()
	key := newTestKey(t)
	rec := &auditlogtest.Recorder{}
	svc := NewExchangeService(newTestVerifier(key), &fakeBindingLookup{bindings: bindings}, ex, WithExchangeAudit(rec, auditScope))
	return svc, signToken(t, key, jwt.SigningMethodRS256, validClaims()), rec
}

func boundTo(audience string) map[string]Binding {
	return map[string]Binding{testIssuer + "|" + testSubject: {ID: "b1", ServiceAccountID: "sa-1", Audience: audience}}
}

func onlyEvent(t *testing.T, rec *auditlogtest.Recorder) auditlog.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("recorded %d events, want 1: %+v", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

func TestExchange_RecordsSuccessAsTheServiceAccount(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{token: AccessToken{Value: "tok", ExpiresInSeconds: 600}}
	svc, projected, rec := newAuditedExchange(t, boundTo(testAudience), ex)

	// Act
	if _, err := svc.Exchange(context.Background(), projected); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	// Assert
	e := onlyEvent(t, rec)
	if e.Action != AuditActionExchange || e.Outcome != auditlog.OutcomeSuccess {
		t.Fatalf("event = %+v", e)
	}
	if e.ProjectID != auditScope || e.ActorType != auditlog.ActorServiceAccount || e.ActorID != "sa-1" || e.ResourceID != "b1" {
		t.Fatalf("event = %+v", e)
	}
	if strings.Contains(e.Metadata, "tok") || strings.Contains(e.Metadata, projected) {
		t.Fatalf("metadata leaks a token: %s", e.Metadata)
	}
}

func TestExchange_RecordsDeniedWithoutNamingWhichCheckFailedToTheCaller(t *testing.T) {
	cases := []struct {
		name       string
		bindings   map[string]Binding
		token      func(string) string
		wantActor  string
		wantReason string
	}{
		{"invalid token", boundTo(testAudience), func(string) string { return "garbage" }, auditActorAnonymous, "invalid_token"},
		{"no binding", map[string]Binding{}, func(p string) string { return p }, auditActorAnonymous, "no_binding"},
		{"audience mismatch", boundTo("other"), func(p string) string { return p }, "sa-1", "audience_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ex := &fakeAssertionExchanger{}
			svc, projected, rec := newAuditedExchange(t, tc.bindings, ex)

			// Act
			_, err := svc.Exchange(context.Background(), tc.token(projected))

			// Assert
			if !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("got %v, want ErrUnauthenticated", err)
			}
			e := onlyEvent(t, rec)
			if e.Outcome != auditlog.OutcomeDenied || e.ActorID != tc.wantActor || e.ActorType != auditlog.ActorServiceAccount {
				t.Fatalf("event = %+v", e)
			}
			if !strings.Contains(e.Metadata, tc.wantReason) {
				t.Fatalf("metadata %q lacks reason %q", e.Metadata, tc.wantReason)
			}
			if strings.Contains(e.Metadata, "garbage") {
				t.Fatalf("metadata echoes the presented token: %s", e.Metadata)
			}
		})
	}
}

func TestExchange_RecordsErrorWhenHydraOrTheBindingLookupFails(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{err: errors.New("hydra down")}
	svc, projected, rec := newAuditedExchange(t, boundTo(testAudience), ex)

	// Act
	_, err := svc.Exchange(context.Background(), projected)

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
	e := onlyEvent(t, rec)
	if e.Outcome != auditlog.OutcomeError || e.ActorID != "sa-1" || !strings.Contains(e.Metadata, "upstream_failed") {
		t.Fatalf("event = %+v", e)
	}
}

func TestExchange_WithoutAuditStillWorks(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{token: AccessToken{Value: "tok"}}
	svc, projected := newExchangeService(t, boundTo(testAudience), ex)

	// Act
	_, err := svc.Exchange(context.Background(), projected)

	// Assert
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
}
