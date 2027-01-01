package e2e

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const loginAuditInternalProjectID = "00000000-0000-0000-0000-000000000000"

type loginAuditRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (r *loginAuditRecorder) Record(_ context.Context, e auditlog.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *loginAuditRecorder) all() []auditlog.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]auditlog.Event(nil), r.events...)
}

// TestLoginAudit_RecordsProvisioningAndLoginsThroughARealHydraFlow drives the
// real Authorization Code flow (real Hydra and Postgres, only Google mocked)
// twice as the same Google account and checks what IAM Admin's callback handler
// records (audit-log-design.md 1.1節): the first login provisions the User and
// logs in, the second only logs in, all as that User in the platform scope.
func TestLoginAudit_RecordsProvisioningAndLoginsThroughARealHydraFlow(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	userRepo := repo.NewUserRepository(pool)
	google := newMockGoogleServer(t, e2eGoogleSubject, e2eGoogleEmail)
	recorder := &loginAuditRecorder{}
	audit, err := hydralogin.NewLoginAudit(recorder, loginAuditInternalProjectID, hydralogin.LoginAuditOptions{})
	if err != nil {
		t.Fatalf("NewLoginAudit: %v", err)
	}

	iamAdminPort := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", iamAdminPort)
	hydra := startHydra(t, ctx, hydraTokenHookURL(iamAdminPort), iamAdminBaseURL, "")
	registerHydraClient(t, hydra.AdminBaseURL)
	startIAMAdminWithLoginAudit(t, iamAdminPort, hydra.AdminBaseURL, google, userRepo,
		&hydralogin.TokenHookHandler{
			Accounts: repo.NewServiceAccountRepository(pool), Operators: repo.NewPlatformOperatorRepository(pool),
			TrustedServices: repo.NewTrustedSystemServiceRepository(pool),
		}, audit)

	// Act
	driveLoginFlow(t, hydra, iamAdminBaseURL)
	driveLoginFlow(t, hydra, iamAdminBaseURL)

	// Assert
	userID, created, err := userRepo.ResolveExternalIdentity(ctx, "google", e2eGoogleSubject, e2eGoogleEmail)
	if err != nil || created {
		t.Fatalf("ResolveExternalIdentity = (%q, %v, %v), want the existing user", userID, created, err)
	}
	events := recorder.all()
	wantActions := []string{hydralogin.AuditActionProvision, hydralogin.AuditActionLogin, hydralogin.AuditActionLogin}
	if len(events) != len(wantActions) {
		t.Fatalf("recorded %d events, want %d (provision, login, login): %+v", len(events), len(wantActions), events)
	}
	for i, e := range events {
		if e.Action != wantActions[i] || e.Outcome != auditlog.OutcomeSuccess || e.ActorType != auditlog.ActorUser ||
			e.ActorID != userID || e.ResourceID != userID || e.ProjectID != loginAuditInternalProjectID {
			t.Errorf("event %d = %+v, want a successful %s by user %s in the platform scope", i, e, wantActions[i], userID)
		}
	}
}
