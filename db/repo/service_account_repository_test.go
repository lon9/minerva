package repo_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// testProjectID is shared with group_repository_test.go.

func TestServiceAccountRepository_GetByIDReturnsNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	_, err := accounts.GetByID(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountRepository_CreateThenGetByIDReturnsInsertedAccount(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	id, err := accounts.Create(ctx, testProjectID, "ci-deployer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := accounts.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.ID != id || got.ProjectID != testProjectID || got.Name != "ci-deployer" {
		t.Fatalf("unexpected service account: %+v", got)
	}
	if got.HydraClientID != nil {
		t.Fatalf("expected hydra_client_id to be nil until Hydra provisioning, got %v", *got.HydraClientID)
	}
	if got.CreatedAt.IsZero() {
		t.Fatalf("expected created_at to be populated, got zero value")
	}
}

func TestServiceAccountRepository_SetHydraClientIDUpdatesTheRow(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	id, err := accounts.Create(ctx, testProjectID, "ci-deployer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := accounts.SetHydraClientID(ctx, id, "hydra-client-1"); err != nil {
		t.Fatalf("SetHydraClientID: %v", err)
	}

	got, err := accounts.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.HydraClientID == nil || *got.HydraClientID != "hydra-client-1" {
		t.Fatalf("expected hydra_client_id to be set to hydra-client-1, got %+v", got.HydraClientID)
	}
}

func TestServiceAccountRepository_SetHydraClientIDReturnsNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	err := accounts.SetHydraClientID(ctx, "00000000-0000-0000-0000-000000000099", "hydra-client-1")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountRepository_GetByHydraClientIDReturnsMatchingAccount(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	id, err := accounts.Create(ctx, testProjectID, "ci-deployer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := accounts.SetHydraClientID(ctx, id, "hydra-client-1"); err != nil {
		t.Fatalf("SetHydraClientID: %v", err)
	}

	got, err := accounts.GetByHydraClientID(ctx, "hydra-client-1")
	if err != nil {
		t.Fatalf("GetByHydraClientID: %v", err)
	}
	if got.ID != id {
		t.Fatalf("got service account %+v, want id %q", got, id)
	}
}

func TestServiceAccountRepository_GetByHydraClientIDReturnsNotFoundForMissingClientID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	_, err := accounts.GetByHydraClientID(ctx, "no-such-hydra-client")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountRepository_DeleteRemovesTheRow(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	id, err := accounts.Create(ctx, testProjectID, "ci-deployer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := accounts.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err = accounts.GetByID(ctx, id)
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v after delete, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountRepository_DeleteReturnsNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	err := accounts.Delete(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountRepository_ListOnlyReturnsAccountsInTheGivenProject(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	const otherProjectID = "00000000-0000-0000-0000-0000000000b2"

	wantID, err := accounts.Create(ctx, testProjectID, "in-project")
	if err != nil {
		t.Fatalf("Create in-project account: %v", err)
	}
	if _, err := accounts.Create(ctx, otherProjectID, "other-project"); err != nil {
		t.Fatalf("Create other-project account: %v", err)
	}

	page, nextPageToken, err := accounts.List(ctx, testProjectID, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != wantID {
		t.Fatalf("expected exactly the in-project account, got %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}

func TestServiceAccountRepository_ListReturnsAllAccountsAcrossPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	const total = 5
	want := map[string]bool{}
	for i := range total {
		id, err := accounts.Create(ctx, testProjectID, fmt.Sprintf("sa-%d", i))
		if err != nil {
			t.Fatalf("create fixture account %d: %v", i, err)
		}
		want[id] = true
	}

	got := map[string]bool{}
	pageToken := ""
	pages := 0
	for {
		page, nextPageToken, err := accounts.List(ctx, testProjectID, 2, pageToken)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		pages++
		if pages > total+1 {
			t.Fatalf("List did not terminate: pageToken loop exceeded expected page count")
		}
		for _, a := range page {
			if got[a.ID] {
				t.Fatalf("account %s returned twice across pages", a.ID)
			}
			got[a.ID] = true
		}
		if nextPageToken == "" {
			break
		}
		pageToken = nextPageToken
	}

	if len(got) != len(want) {
		t.Fatalf("got %d accounts, want %d", len(got), len(want))
	}
	for id := range want {
		if !got[id] {
			t.Fatalf("missing account %s from paginated listing", id)
		}
	}
}

func TestServiceAccountRepository_SetHydraClientIDReplacesAPreviouslySetClientID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	id, err := accounts.Create(ctx, testProjectID, "ci-deployer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := accounts.SetHydraClientID(ctx, id, "hydra-client-1"); err != nil {
		t.Fatalf("first SetHydraClientID: %v", err)
	}

	if err := accounts.SetHydraClientID(ctx, id, "hydra-client-2"); err != nil {
		t.Fatalf("second SetHydraClientID: %v", err)
	}

	got, err := accounts.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.HydraClientID == nil || *got.HydraClientID != "hydra-client-2" {
		t.Fatalf("expected hydra_client_id hydra-client-2, got %+v", got.HydraClientID)
	}
	if _, err := accounts.GetByHydraClientID(ctx, "hydra-client-1"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("replaced client id still resolves: err = %v, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountRepository_DeleteAlsoRemovesTheClientBindingSoItsClientIDIsReusable(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	id, err := accounts.Create(ctx, testProjectID, "ci-deployer")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := accounts.SetHydraClientID(ctx, id, "hydra-client-1"); err != nil {
		t.Fatalf("SetHydraClientID: %v", err)
	}

	if err := accounts.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if _, err := accounts.GetByHydraClientID(ctx, "hydra-client-1"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("deleted account's client id still resolves: err = %v, want repo.ErrNotFound", err)
	}
	otherID, err := accounts.Create(ctx, testProjectID, "other")
	if err != nil {
		t.Fatalf("Create other: %v", err)
	}
	if err := accounts.SetHydraClientID(ctx, otherID, "hydra-client-1"); err != nil {
		t.Fatalf("reusing the deleted account's client id: %v", err)
	}
}

func TestServiceAccountRepository_ListReturnsAccountsWithAndWithoutAClientCredentialsBinding(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	withClient, err := accounts.Create(ctx, testProjectID, "with-client")
	if err != nil {
		t.Fatalf("Create with-client: %v", err)
	}
	if err := accounts.SetHydraClientID(ctx, withClient, "hydra-client-1"); err != nil {
		t.Fatalf("SetHydraClientID: %v", err)
	}
	withoutClient, err := accounts.Create(ctx, testProjectID, "without-client")
	if err != nil {
		t.Fatalf("Create without-client: %v", err)
	}

	got, _, err := accounts.List(ctx, testProjectID, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(got) != 2 {
		t.Fatalf("List returned %d accounts, want 2 (the LEFT JOIN must keep accounts without a binding): %+v", len(got), got)
	}
	byID := map[string]repo.ServiceAccount{}
	for _, a := range got {
		byID[a.ID] = a
	}
	if a := byID[withClient]; a.HydraClientID == nil || *a.HydraClientID != "hydra-client-1" {
		t.Fatalf("with-client HydraClientID = %v, want hydra-client-1", a.HydraClientID)
	}
	if a := byID[withoutClient]; a.HydraClientID != nil {
		t.Fatalf("without-client HydraClientID = %q, want nil", *a.HydraClientID)
	}
}

func TestServiceAccountRepository_DeleteRemovesItsRoleBindingsAndGroupMembershipsOnly(t *testing.T) {
	// Arrange: role_bindings and group_members reference a principal without a
	// foreign key, so only Delete can clean them up.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)
	groups := repo.NewGroupRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "deployer", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	groupID, err := groups.Create(ctx, testProjectID, "ci")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	doomedID, err := accounts.Create(ctx, testProjectID, "doomed")
	if err != nil {
		t.Fatalf("create doomed account: %v", err)
	}
	keptID, err := accounts.Create(ctx, testProjectID, "kept")
	if err != nil {
		t.Fatalf("create kept account: %v", err)
	}
	doomed := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: doomedID}
	kept := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: keptID}
	for _, p := range []rbac.Principal{doomed, kept} {
		if _, err := bindings.Create(ctx, rbac.RoleBinding{ProjectID: testProjectID, Principal: p, RoleID: roleID}); err != nil {
			t.Fatalf("create binding for %s: %v", p.ID, err)
		}
		if err := groups.AddMember(ctx, groupID, p); err != nil {
			t.Fatalf("add member %s: %v", p.ID, err)
		}
	}

	// Act
	if err := accounts.Delete(ctx, doomedID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Assert
	remaining, err := bindings.ListByProject(ctx, testProjectID)
	if err != nil {
		t.Fatalf("list bindings: %v", err)
	}
	if len(remaining) != 1 || remaining[0].Principal != kept {
		t.Fatalf("bindings = %+v, want only the kept account's", remaining)
	}
	members, err := groups.ListMembers(ctx, groupID)
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if len(members) != 1 || members[0] != kept {
		t.Fatalf("members = %+v, want only the kept account", members)
	}
}

func TestServiceAccountRepository_ProvisioningFlagLastsUntilTheHydraClientIDIsSet(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)
	stuck, err := accounts.CreateProvisioning(ctx, testProjectID, "stuck")
	if err != nil {
		t.Fatalf("CreateProvisioning: %v", err)
	}
	done, err := accounts.CreateProvisioning(ctx, testProjectID, "done")
	if err != nil {
		t.Fatalf("CreateProvisioning: %v", err)
	}
	if _, err := accounts.Create(ctx, testProjectID, "no-credentials"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := accounts.SetHydraClientID(ctx, done, "sa-"+done); err != nil {
		t.Fatalf("SetHydraClientID: %v", err)
	}

	// Act
	future, err := accounts.ListStaleProvisioning(ctx, time.Now().Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("ListStaleProvisioning: %v", err)
	}
	past, err := accounts.ListStaleProvisioning(ctx, time.Now().Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("ListStaleProvisioning: %v", err)
	}

	// Assert: only the account whose provisioning never finished, and only once it is old enough
	if len(future) != 1 || future[0].ID != stuck {
		t.Fatalf("stale accounts = %+v, want only %s", future, stuck)
	}
	if len(past) != 0 {
		t.Fatalf("accounts newer than the cutoff were listed: %+v", past)
	}
}

// A taken name must be told apart from a database failure: IAM Admin answers
// AlreadyExists for it. The name is unique within one Project only.
func TestServiceAccountRepository_returnsAlreadyExistsForATakenNameInTheProject(t *testing.T) {
	ctx := context.Background()
	r := repo.NewServiceAccountRepository(dbtest.NewPostgres(t))
	project := "11111111-1111-1111-1111-111111111111"
	if _, err := r.Create(ctx, project, "taken"); err != nil {
		t.Fatalf("create: %v", err)
	}

	_, createErr := r.Create(ctx, project, "taken")
	_, provisioningErr := r.CreateProvisioning(ctx, project, "taken")

	for op, err := range map[string]error{"Create": createErr, "CreateProvisioning": provisioningErr} {
		if !errors.Is(err, repo.ErrServiceAccountAlreadyExists) {
			t.Errorf("%s: err = %v, want ErrServiceAccountAlreadyExists", op, err)
		}
	}
	if _, err := r.Create(ctx, "22222222-2222-2222-2222-222222222222", "taken"); err != nil {
		t.Errorf("same name in another project: %v", err)
	}
}

func TestServiceAccountRepository_CreateWithLabelsKeepsTheLabels(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	accounts := repo.NewServiceAccountRepository(pool)

	labeled, err := accounts.CreateWithLabels(ctx, testProjectID, "managed", map[string]string{"paas.dev/managed-by": "console"})
	if err != nil {
		t.Fatalf("CreateWithLabels: %v", err)
	}
	plain, err := accounts.Create(ctx, testProjectID, "plain")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := accounts.GetByID(ctx, labeled)
	if err != nil || got.Labels["paas.dev/managed-by"] != "console" {
		t.Fatalf("GetByID labels = %v (err %v)", got.Labels, err)
	}
	listed, _, err := accounts.List(ctx, testProjectID, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, a := range listed {
		if a.ID == labeled && a.Labels["paas.dev/managed-by"] != "console" {
			t.Fatalf("List labels = %v", a.Labels)
		}
		if a.ID == plain && len(a.Labels) != 0 {
			t.Fatalf("an account created without labels has %v", a.Labels)
		}
	}
}
