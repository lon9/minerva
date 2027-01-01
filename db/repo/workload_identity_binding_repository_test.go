package repo_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

const (
	wiTestIssuer   = "https://kubernetes.default.svc"
	wiTestAudience = "minerva-platform"
)

func newWorkloadIdentityFixture(t *testing.T) (*repo.WorkloadIdentityBindingRepository, string) {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	saID, err := repo.NewServiceAccountRepository(pool).Create(ctx, testProjectID, "web")
	if err != nil {
		t.Fatalf("create service account: %v", err)
	}
	return repo.NewWorkloadIdentityBindingRepository(pool), saID
}

func TestWorkloadIdentityBindingRepository_CreateThenGetByIssuerSubject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings, saID := newWorkloadIdentityFixture(t)

	// Act
	created, err := bindings.Create(ctx, saID, wiTestIssuer, "system:serviceaccount:env-1:web", wiTestAudience)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := bindings.GetByIssuerSubject(ctx, wiTestIssuer, "system:serviceaccount:env-1:web")

	// Assert
	if err != nil {
		t.Fatalf("GetByIssuerSubject: %v", err)
	}
	if got.ID != created.ID || got.ServiceAccountID != saID || got.Audience != wiTestAudience {
		t.Fatalf("got %+v", got)
	}
	if got.HydraGrantID != nil {
		t.Fatalf("grant id must be nil before registration, got %v", *got.HydraGrantID)
	}
}

func TestWorkloadIdentityBindingRepository_GetByIssuerSubjectReturnsNotFound(t *testing.T) {
	// Arrange
	bindings, _ := newWorkloadIdentityFixture(t)

	// Act
	_, err := bindings.GetByIssuerSubject(context.Background(), wiTestIssuer, "nobody")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got %v, want repo.ErrNotFound", err)
	}
}

func TestWorkloadIdentityBindingRepository_CreateRejectsDuplicateIssuerSubject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings, saID := newWorkloadIdentityFixture(t)
	if _, err := bindings.Create(ctx, saID, wiTestIssuer, "s", wiTestAudience); err != nil {
		t.Fatalf("first Create: %v", err)
	}

	// Act
	_, err := bindings.Create(ctx, saID, wiTestIssuer, "s", wiTestAudience)

	// Assert
	if !errors.Is(err, repo.ErrWorkloadIdentityBindingAlreadyExists) {
		t.Fatalf("got %v, want ErrWorkloadIdentityBindingAlreadyExists", err)
	}
}

func TestWorkloadIdentityBindingRepository_SetHydraGrantIDThenGetByID(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings, saID := newWorkloadIdentityFixture(t)
	created, err := bindings.Create(ctx, saID, wiTestIssuer, "s", wiTestAudience)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Act
	if err := bindings.SetHydraGrantID(ctx, created.ID, "grant-1"); err != nil {
		t.Fatalf("SetHydraGrantID: %v", err)
	}
	got, err := bindings.GetByID(ctx, created.ID)

	// Assert
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.HydraGrantID == nil || *got.HydraGrantID != "grant-1" {
		t.Fatalf("got %+v", got)
	}
}

func TestWorkloadIdentityBindingRepository_ListByServiceAccountReturnsOnlyItsBindings(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings, saID := newWorkloadIdentityFixture(t)
	if _, err := bindings.Create(ctx, saID, wiTestIssuer, "a", wiTestAudience); err != nil {
		t.Fatalf("Create a: %v", err)
	}
	if _, err := bindings.Create(ctx, saID, wiTestIssuer, "b", wiTestAudience); err != nil {
		t.Fatalf("Create b: %v", err)
	}

	// Act
	got, err := bindings.ListByServiceAccount(ctx, saID)
	other, otherErr := bindings.ListByServiceAccount(ctx, "00000000-0000-0000-0000-000000000099")

	// Assert
	if err != nil || otherErr != nil {
		t.Fatalf("List: %v / %v", err, otherErr)
	}
	if len(got) != 2 || len(other) != 0 {
		t.Fatalf("got %d bindings for the account and %d for another", len(got), len(other))
	}
}

func TestWorkloadIdentityBindingRepository_ListByProjectExcludesOtherProjects(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)
	bindings := repo.NewWorkloadIdentityBindingRepository(pool)
	for i, projectID := range []string{testProjectID, testProjectID, "00000000-0000-0000-0000-0000000000f2"} {
		name := fmt.Sprintf("web-%d", i)
		saID, err := accounts.Create(ctx, projectID, name)
		if err != nil {
			t.Fatalf("create service account: %v", err)
		}
		if _, err := bindings.Create(ctx, saID, wiTestIssuer, name, wiTestAudience); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	// Act
	got, err := bindings.ListByProject(ctx, testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("ListByProject: %v", err)
	}
	var subjects []string
	for _, b := range got {
		subjects = append(subjects, b.Subject)
	}
	slices.Sort(subjects)
	if !slices.Equal(subjects, []string{"web-0", "web-1"}) {
		t.Fatalf("subjects = %v, want only this Project's", subjects)
	}
}

func TestWorkloadIdentityBindingRepository_DeleteRemovesRowAndReportsMissing(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings, saID := newWorkloadIdentityFixture(t)
	created, err := bindings.Create(ctx, saID, wiTestIssuer, "s", wiTestAudience)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Act
	first := bindings.Delete(ctx, created.ID)
	second := bindings.Delete(ctx, created.ID)

	// Assert
	if first != nil {
		t.Fatalf("first Delete: %v", first)
	}
	if !errors.Is(second, repo.ErrNotFound) {
		t.Fatalf("second Delete = %v, want repo.ErrNotFound", second)
	}
}

func TestWorkloadIdentityBindingRepository_DeletingServiceAccountCascadesToBindings(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)
	bindings := repo.NewWorkloadIdentityBindingRepository(pool)
	saID, err := accounts.Create(ctx, testProjectID, "web")
	if err != nil {
		t.Fatalf("create service account: %v", err)
	}
	if _, err := bindings.Create(ctx, saID, wiTestIssuer, "s", wiTestAudience); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Act
	if err := accounts.Delete(ctx, saID); err != nil {
		t.Fatalf("delete service account: %v", err)
	}
	_, err = bindings.GetByIssuerSubject(ctx, wiTestIssuer, "s")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got %v, want repo.ErrNotFound (a binding must not outlive its ServiceAccount)", err)
	}
}

func TestWorkloadIdentityBindingRepository_ListByIssuerReturnsOnlyThatIssuersBindings(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings, saID := newWorkloadIdentityFixture(t)
	for _, c := range []struct{ issuer, subject string }{
		{wiTestIssuer, "system:serviceaccount:env-1:web"},
		{wiTestIssuer, "system:serviceaccount:env-1:api"},
		{"https://other.example", "system:serviceaccount:env-1:web"},
	} {
		if _, err := bindings.Create(ctx, saID, c.issuer, c.subject, wiTestAudience); err != nil {
			t.Fatalf("Create(%s, %s): %v", c.issuer, c.subject, err)
		}
	}

	// Act
	got, err := bindings.ListByIssuer(ctx, wiTestIssuer)

	// Assert
	if err != nil {
		t.Fatalf("ListByIssuer: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d bindings, want 2 for %s: %+v", len(got), wiTestIssuer, got)
	}
	for _, b := range got {
		if b.Issuer != wiTestIssuer {
			t.Fatalf("got a binding for issuer %s, want only %s", b.Issuer, wiTestIssuer)
		}
	}
}
