package e2e

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// TestServiceAccountDeletion_RemovesHydraClientBindingsAndMemberships covers
// deleting a single ServiceAccount (resource-deletion-cascade #2/#3) against
// real Postgres and Hydra: the Hydra client stops authenticating, and the
// role_bindings and group_members rows that name the account by a polymorphic
// principal id (no foreign key) are gone, while another account's rows stay.
func TestServiceAccountDeletion_RemovesHydraClientBindingsAndMemberships(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)
	roles := repo.NewRoleRepository(pool)
	roleBindings := repo.NewRoleBindingRepository(pool)
	groups := repo.NewGroupRepository(pool)

	port := freePort(t)
	hydra := startHydra(t, ctx, hydraTokenHookURL(port), fmt.Sprintf("http://127.0.0.1:%d", port), "")
	mux := http.NewServeMux()
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{
		Accounts: accounts, Operators: repo.NewPlatformOperatorRepository(pool),
		TrustedServices:  repo.NewTrustedSystemServiceRepository(pool),
		WorkloadBindings: repo.NewWorkloadIdentityBindingRepository(pool),
	})
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })

	service := admin.NewServiceAccountService(accounts, &hydralogin.HydraClient{AdminURL: hydra.AdminBaseURL})

	// Arrange: two accounts in one project, each bound to a role and a group.
	projectID := uuid.New().String()
	roleID, err := roles.Create(ctx, repo.Role{Type: "custom", ProjectID: &projectID, Name: "cascade-role"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	groupID, err := groups.Create(ctx, projectID, "cascade-group")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	doomed, doomedSecret := createAccountWithGrants(t, service, roleBindings, groups, projectID, "doomed", roleID, groupID)
	keeper, keeperSecret := createAccountWithGrants(t, service, roleBindings, groups, projectID, "keeper", roleID, groupID)

	if got := clientCredentialsStatus(t, hydra.PublicBaseURL, *doomed.HydraClientID, doomedSecret); got != http.StatusOK {
		t.Fatalf("token status before delete = %d, want 200", got)
	}

	// Act
	if err := service.Delete(ctx, doomed.ID); err != nil {
		t.Fatalf("Delete service account: %v", err)
	}

	// Assert
	if got := clientCredentialsStatus(t, hydra.PublicBaseURL, *doomed.HydraClientID, doomedSecret); got != http.StatusUnauthorized {
		t.Errorf("token status after delete = %d, want 401", got)
	}
	if got := clientCredentialsStatus(t, hydra.PublicBaseURL, *keeper.HydraClientID, keeperSecret); got != http.StatusOK {
		t.Errorf("another account's token status = %d, want 200", got)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM role_bindings WHERE principal_type = 'service_account' AND principal_id = $1`, doomed.ID); n != 0 {
		t.Errorf("role_bindings left for the deleted account = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM group_members WHERE member_type = 'service_account' AND member_id = $1`, doomed.ID); n != 0 {
		t.Errorf("group_members left for the deleted account = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM role_bindings WHERE principal_id = $1`, keeper.ID); n != 1 {
		t.Errorf("another account's role_bindings = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM group_members WHERE member_id = $1`, keeper.ID); n != 1 {
		t.Errorf("another account's group_members = %d, want 1", n)
	}
}

func createAccountWithGrants(
	t *testing.T, service *admin.ServiceAccountService, roleBindings *repo.RoleBindingRepository,
	groups *repo.GroupRepository, projectID, name, roleID, groupID string,
) (repo.ServiceAccount, string) {
	t.Helper()
	ctx := context.Background()
	account, _, secret, err := service.Create(ctx, projectID, name)
	if err != nil {
		t.Fatalf("create service account %s: %v", name, err)
	}
	principal := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: account.ID}
	if _, err := roleBindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: principal, RoleID: roleID}); err != nil {
		t.Fatalf("bind role to %s: %v", name, err)
	}
	if err := groups.AddMember(ctx, groupID, principal); err != nil {
		t.Fatalf("add %s to group: %v", name, err)
	}
	return account, secret
}

// clientCredentialsStatus returns the HTTP status of a client_credentials
// grant. Hydra answers 401 for a client it no longer knows.
func clientCredentialsStatus(t *testing.T, hydraPublicURL, clientID, secret string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, hydraPublicURL+"/oauth2/token",
		strings.NewReader(url.Values{"grant_type": {"client_credentials"}}.Encode()))
	if err != nil {
		t.Fatalf("build client_credentials request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client_credentials grant: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}
