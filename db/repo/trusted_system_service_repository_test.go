package repo_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

func insertTrustedSystemServiceFixtureServiceAccount(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO service_accounts (project_id, name) VALUES (gen_random_uuid(), $1) RETURNING id`, name,
	).Scan(&id); err != nil {
		t.Fatalf("insert fixture service account: %v", err)
	}
	return id
}

func insertTrustedSystemServiceFixtureUser(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (email) VALUES ($1) RETURNING id`, email).Scan(&id); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}
	return id
}

// isRegistered reports whether serviceAccountID has a registry row, via
// GetByServiceAccountID (the lookup the token hook uses, ADR-0049).
func isRegistered(t *testing.T, ctx context.Context, trusted *repo.TrustedSystemServiceRepository, serviceAccountID string) bool {
	t.Helper()
	_, err := trusted.GetByServiceAccountID(ctx, serviceAccountID)
	if errors.Is(err, repo.ErrNotFound) {
		return false
	}
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	return true
}

func TestTrustedSystemServiceRepository_UnregisteredServiceAccountIsNotRegistered(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "untrusted-sa")

	got := isRegistered(t, ctx, trusted, serviceAccountID)
	if got {
		t.Fatal("expected unregistered service account to not be trusted")
	}
}

func TestTrustedSystemServiceRepository_RegisterMakesServiceAccountRegistered(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "trusted-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator@example.com")

	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	got := isRegistered(t, ctx, trusted, serviceAccountID)
	if !got {
		t.Fatal("expected registered service account to be trusted")
	}
}

func TestTrustedSystemServiceRepository_RegisterIsIdempotent(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "idempotent-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator2@example.com")

	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("second Register (idempotent re-registration): %v", err)
	}

	got := isRegistered(t, ctx, trusted, serviceAccountID)
	if !got {
		t.Fatal("expected service account to remain trusted after idempotent re-register")
	}
}

func TestTrustedSystemServiceRepository_RevokeRemovesTrust(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "revoke-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator3@example.com")
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	if err := trusted.Revoke(ctx, serviceAccountID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	got := isRegistered(t, ctx, trusted, serviceAccountID)
	if got {
		t.Fatal("expected revoked service account to no longer be trusted")
	}
}

func TestTrustedSystemServiceRepository_RevokeOfUnregisteredServiceAccountIsANoop(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "never-trusted-sa")

	if err := trusted.Revoke(ctx, serviceAccountID); err != nil {
		t.Fatalf("Revoke of an unregistered service account should be a no-op, got: %v", err)
	}
}

func TestTrustedSystemServiceRepository_ListReturnsRegisteredServiceAccountsWithGrantMetadata(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "list-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator4@example.com")
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	page, _, err := trusted.List(ctx, 1000, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var found *repo.TrustedSystemService
	for i := range page {
		if page[i].ServiceAccountID == serviceAccountID {
			found = &page[i]
		}
	}
	if found == nil {
		t.Fatalf("List() = %v, want it to include registered service account %q", page, serviceAccountID)
	}
	if found.GrantedBy != grantedBy {
		t.Fatalf("GrantedBy = %q, want %q", found.GrantedBy, grantedBy)
	}
	if found.GrantedAt.IsZero() {
		t.Fatal("expected GrantedAt to be populated")
	}
}

func TestTrustedSystemServiceRepository_RegisterThenGetByServiceNameReturnsEndpoint(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "catalog-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator5@example.com")
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "project", "http://project-admin:8083", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	got, err := trusted.GetByServiceName(ctx, "project")
	if err != nil {
		t.Fatalf("GetByServiceName: %v", err)
	}
	if got.ServiceAccountID != serviceAccountID {
		t.Fatalf("ServiceAccountID = %q, want %q", got.ServiceAccountID, serviceAccountID)
	}
	if got.OperatorEndpoint == nil || *got.OperatorEndpoint != "http://project-admin:8083" {
		t.Fatalf("OperatorEndpoint = %v, want %q", got.OperatorEndpoint, "http://project-admin:8083")
	}
}

func TestTrustedSystemServiceRepository_GetByServiceName_returnsNotFoundWhenMissing(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	if _, err := trusted.GetByServiceName(ctx, "nonexistent"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestTrustedSystemServiceRepository_RegisterWithoutServiceNameLeavesEndpointUnset(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "no-endpoint-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator6@example.com")
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	page, _, err := trusted.List(ctx, 1000, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, s := range page {
		if s.ServiceAccountID == serviceAccountID {
			if s.ServiceName != nil || s.OperatorEndpoint != nil {
				t.Fatalf("expected nil ServiceName/OperatorEndpoint, got %+v", s)
			}
			return
		}
	}
	t.Fatalf("registered service account %q not found in List()", serviceAccountID)
}

func TestTrustedSystemServiceRepository_GetByServiceAccountID_returnsRegistryRowWithServiceName(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "project-service-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator@example.com")
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "project", "project.internal:8080", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Act
	got, err := trusted.GetByServiceAccountID(ctx, serviceAccountID)

	// Assert
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if got.ServiceAccountID != serviceAccountID {
		t.Errorf("ServiceAccountID = %q, want %q", got.ServiceAccountID, serviceAccountID)
	}
	if got.ServiceName == nil || *got.ServiceName != "project" {
		t.Errorf("ServiceName = %v, want %q", got.ServiceName, "project")
	}
}

func TestTrustedSystemServiceRepository_GetByServiceAccountID_leavesServiceNameNilWhenNotSet(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "nameless-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator@example.com")
	if err := trusted.Register(ctx, serviceAccountID, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Act
	got, err := trusted.GetByServiceAccountID(ctx, serviceAccountID)

	// Assert
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if got.ServiceName != nil {
		t.Errorf("ServiceName = %q, want nil", *got.ServiceName)
	}
}

func TestTrustedSystemServiceRepository_GetByServiceAccountID_returnsNotFoundForUnregisteredServiceAccount(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	serviceAccountID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "tenant-sa")

	// Act
	_, err := trusted.GetByServiceAccountID(ctx, serviceAccountID)

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTrustedSystemServiceRepository_SetLifecycleThenListRegisteredServicesReturnsIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "build-sa")
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op@example.com")
	if err := trusted.Register(ctx, saID, userID, "build", "build:9000", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}
	want := repo.ServiceLifecycle{
		Enablement:             "OPT_IN",
		DependsOn:              []repo.ServiceDependency{{ServiceName: "iam", Kind: "HARD"}, {ServiceName: "storage", Kind: "SOFT"}},
		HandlesProjectDeletion: true,
		Description:            "Build container images from source",
	}

	// Act
	if err := trusted.SetLifecycle(ctx, "build", want); err != nil {
		t.Fatalf("SetLifecycle: %v", err)
	}
	got, err := trusted.ListLifecycles(ctx)

	// Assert
	if err != nil {
		t.Fatalf("ListLifecycles: %v", err)
	}
	if len(got) != 1 || got[0].ServiceName != "build" {
		t.Fatalf("ListLifecycles = %+v, want exactly the build service", got)
	}
	if !reflect.DeepEqual(got[0].Lifecycle, want) {
		t.Fatalf("lifecycle = %+v, want %+v", got[0].Lifecycle, want)
	}
}

func TestTrustedSystemServiceRepository_ListLifecyclesOmitsServicesWithoutAServiceName(t *testing.T) {
	// Arrange: a pure caller SA registered without a service_name has no lifecycle.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "caller-sa")
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op@example.com")
	if err := trusted.Register(ctx, saID, userID, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Act
	got, err := trusted.ListLifecycles(ctx)

	// Assert
	if err != nil || len(got) != 0 {
		t.Fatalf("ListLifecycles = %+v, %v; want empty", got, err)
	}
}

func TestTrustedSystemServiceRepository_OptInServicesReturnsOnlyTheOptInOnes(t *testing.T) {
	// Arrange: ADR-0100 masks only OPT_IN services; ALWAYS_ON and a service that
	// has not declared its lifecycle yet (enablement NULL) are never masked.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op@example.com")
	for _, svc := range []struct{ name, enablement string }{
		{"storage", "OPT_IN"},
		{"config", "OPT_IN"},
		{"project", "ALWAYS_ON"},
		{"undeclared", ""},
	} {
		saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, svc.name+"-sa")
		if err := trusted.Register(ctx, saID, userID, svc.name, svc.name+":9000", ""); err != nil {
			t.Fatalf("Register %s: %v", svc.name, err)
		}
		if svc.enablement == "" {
			continue
		}
		if err := trusted.SetLifecycle(ctx, svc.name, repo.ServiceLifecycle{Enablement: svc.enablement}); err != nil {
			t.Fatalf("SetLifecycle %s: %v", svc.name, err)
		}
	}

	// Act
	got, err := trusted.OptInServices(ctx)

	// Assert
	if err != nil {
		t.Fatalf("OptInServices: %v", err)
	}
	if want := []string{"config", "storage"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OptInServices = %v, want %v", got, want)
	}
}

func TestTrustedSystemServiceRepository_SetLifecycleFailsForAnUnknownServiceName(t *testing.T) {
	ctx := context.Background()
	trusted := repo.NewTrustedSystemServiceRepository(dbtest.NewPostgres(t))

	err := trusted.SetLifecycle(ctx, "ghost", repo.ServiceLifecycle{Enablement: "ALWAYS_ON"})

	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("SetLifecycle = %v, want ErrNotFound", err)
	}
}

func TestTrustedSystemServiceRepository_RegisterWithServiceGroupStoresItAndLeavesServiceNameIndependent(t *testing.T) {
	// Arrange: a per-cluster SA belongs to a service's group without being
	// that service's registry row (service_name stays UNIQUE, ADR-0098).
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "orchestrator-cluster-b")
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op-group@example.com")

	// Act
	if err := trusted.Register(ctx, saID, userID, "", "", "orchestrator"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	got, err := trusted.GetByServiceAccountID(ctx, saID)

	// Assert
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if got.ServiceGroup == nil || *got.ServiceGroup != "orchestrator" {
		t.Fatalf("ServiceGroup = %v, want orchestrator", got.ServiceGroup)
	}
	if got.ServiceName != nil {
		t.Fatalf("ServiceName = %v, want nil", *got.ServiceName)
	}
}

func TestTrustedSystemServiceRepository_RegisterWithoutServiceGroupLeavesItNil(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "plain-sa")
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op-nogroup@example.com")

	// Act
	if err := trusted.Register(ctx, saID, userID, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}
	got, err := trusted.GetByServiceAccountID(ctx, saID)

	// Assert
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if got.ServiceGroup != nil {
		t.Fatalf("ServiceGroup = %q, want nil", *got.ServiceGroup)
	}
}

func TestTrustedSystemServiceRepository_SetLifecycleStoresGrantableRolesAndOverwritesThem(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "build-roles-sa")
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op-roles@example.com")
	if err := trusted.Register(ctx, saID, userID, "build", "build:9000", "build"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	first := repo.ServiceLifecycle{Enablement: "OPT_IN", GrantableRoles: []string{"registry.repositories.publisher", "registry.repositories.tagCleaner"}}
	second := repo.ServiceLifecycle{Enablement: "OPT_IN", GrantableRoles: []string{"registry.repositories.publisher"}}

	// Act
	if err := trusted.SetLifecycle(ctx, "build", first); err != nil {
		t.Fatalf("SetLifecycle first: %v", err)
	}
	gotFirst, err := trusted.GrantableRoles(ctx, "build")
	if err != nil {
		t.Fatalf("GrantableRoles first: %v", err)
	}
	if err := trusted.SetLifecycle(ctx, "build", second); err != nil {
		t.Fatalf("SetLifecycle second: %v", err)
	}
	gotSecond, err := trusted.GrantableRoles(ctx, "build")
	if err != nil {
		t.Fatalf("GrantableRoles second: %v", err)
	}
	listed, err := trusted.ListLifecycles(ctx)

	// Assert
	if !reflect.DeepEqual(gotFirst, first.GrantableRoles) {
		t.Fatalf("first GrantableRoles = %v, want %v", gotFirst, first.GrantableRoles)
	}
	if !reflect.DeepEqual(gotSecond, second.GrantableRoles) {
		t.Fatalf("second GrantableRoles = %v, want %v (declaration is replaced, not merged)", gotSecond, second.GrantableRoles)
	}
	if err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0].Lifecycle.GrantableRoles, second.GrantableRoles) {
		t.Fatalf("ListLifecycles = %+v, %v, want the replaced grantable roles", listed, err)
	}
}

func TestTrustedSystemServiceRepository_GrantableRolesIsEmptyBeforeAnyDeclarationAndNotFoundForUnknownService(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	saID := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "undeclared-sa")
	userID := insertTrustedSystemServiceFixtureUser(t, pool, "op-undeclared@example.com")
	if err := trusted.Register(ctx, saID, userID, "undeclared", "undeclared:9000", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Act
	roles, err := trusted.GrantableRoles(ctx, "undeclared")
	_, missingErr := trusted.GrantableRoles(ctx, "no-such-service")

	// Assert
	if err != nil || len(roles) != 0 {
		t.Fatalf("GrantableRoles = %v, %v, want empty and no error", roles, err)
	}
	if !errors.Is(missingErr, repo.ErrNotFound) {
		t.Fatalf("GrantableRoles(unknown) err = %v, want ErrNotFound", missingErr)
	}
}

func TestTrustedSystemServiceRepository_SetReceivesOperatorNotificationsIsVisibleOnListAndGet(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator@example.com")
	automation := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "automation-sa")
	internal := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "internal-sa")
	for _, id := range []string{automation, internal} {
		if err := trusted.Register(ctx, id, grantedBy, "", "", ""); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}

	if err := trusted.SetReceivesOperatorNotifications(ctx, automation, true); err != nil {
		t.Fatalf("SetReceivesOperatorNotifications: %v", err)
	}

	got, err := trusted.GetByServiceAccountID(ctx, automation)
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if !got.ReceivesOperatorNotifications {
		t.Error("automation SA: ReceivesOperatorNotifications = false, want true")
	}
	list, _, err := trusted.List(ctx, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	flags := map[string]bool{}
	for _, s := range list {
		flags[s.ServiceAccountID] = s.ReceivesOperatorNotifications
	}
	if !flags[automation] || flags[internal] {
		t.Errorf("List flags = %v, want only the automation SA flagged", flags)
	}
}

func TestTrustedSystemServiceRepository_SetReceivesOperatorNotificationsCanBeTurnedOff(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator@example.com")
	id := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "automation-sa")
	if err := trusted.Register(ctx, id, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}
	for _, receives := range []bool{true, false} {
		if err := trusted.SetReceivesOperatorNotifications(ctx, id, receives); err != nil {
			t.Fatalf("SetReceivesOperatorNotifications(%v): %v", receives, err)
		}
	}

	got, err := trusted.GetByServiceAccountID(ctx, id)
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if got.ReceivesOperatorNotifications {
		t.Error("ReceivesOperatorNotifications = true after being turned off")
	}
}

func TestTrustedSystemServiceRepository_SetReceivesOperatorNotificationsRejectsAnUnregisteredServiceAccount(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	id := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "untrusted-sa")

	err := trusted.SetReceivesOperatorNotifications(ctx, id, true)

	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTrustedSystemServiceRepository_ReRegisteringKeepsTheNotificationFlag(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator@example.com")
	id := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "automation-sa")
	if err := trusted.Register(ctx, id, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := trusted.SetReceivesOperatorNotifications(ctx, id, true); err != nil {
		t.Fatalf("SetReceivesOperatorNotifications: %v", err)
	}

	if err := trusted.Register(ctx, id, grantedBy, "svc", "svc:9000", ""); err != nil {
		t.Fatalf("re-Register: %v", err)
	}

	got, err := trusted.GetByServiceAccountID(ctx, id)
	if err != nil {
		t.Fatalf("GetByServiceAccountID: %v", err)
	}
	if !got.ReceivesOperatorNotifications {
		t.Error("re-registering reset ReceivesOperatorNotifications; it is set only by SetReceivesOperatorNotifications")
	}
}

func TestTrustedSystemServiceRepository_FilterRegisteredReturnsOnlyRegisteredServiceAccounts(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	registered := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "registered-sa")
	ordinary := insertTrustedSystemServiceFixtureServiceAccount(t, pool, "ordinary-sa")
	grantedBy := insertTrustedSystemServiceFixtureUser(t, pool, "operator-filter@example.com")
	if err := trusted.Register(ctx, registered, grantedBy, "", "", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Act
	got, err := trusted.FilterRegistered(ctx, []string{registered, ordinary})

	// Assert
	if err != nil {
		t.Fatalf("FilterRegistered: %v", err)
	}
	if !reflect.DeepEqual(got, []string{registered}) {
		t.Fatalf("FilterRegistered = %v, want [%s]", got, registered)
	}
}

func TestTrustedSystemServiceRepository_FilterRegisteredWithNoIDsReturnsNothing(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	trusted := repo.NewTrustedSystemServiceRepository(pool)

	// Act
	got, err := trusted.FilterRegistered(context.Background(), nil)

	// Assert
	if err != nil || len(got) != 0 {
		t.Fatalf("FilterRegistered(nil) = %v, %v; want empty, nil", got, err)
	}
}
