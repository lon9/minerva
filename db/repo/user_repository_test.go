package repo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

func TestUserRepository_GetByIDReturnsNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	_, err := users.GetByID(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestUserRepository_GetByIDReturnsInsertedUser(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "alice@example.com").Scan(&id); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	got, err := users.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.ID != id || got.Email != "alice@example.com" {
		t.Fatalf("unexpected user: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatalf("expected created_at to be populated, got zero value")
	}
}

func TestUserRepository_ListReturnsAllUsersAcrossPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	const total = 5
	want := map[string]bool{}
	for i := range total {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "user@example.com").Scan(&id); err != nil {
			t.Fatalf("insert fixture user %d: %v", i, err)
		}
		want[id] = true
	}

	got := map[string]bool{}
	pageToken := ""
	pages := 0
	for {
		page, nextPageToken, err := users.List(ctx, 2, pageToken)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		pages++
		if pages > total+1 {
			t.Fatalf("List did not terminate: pageToken loop exceeded expected page count")
		}
		for _, u := range page {
			if got[u.ID] {
				t.Fatalf("user %s returned twice across pages", u.ID)
			}
			got[u.ID] = true
		}
		if nextPageToken == "" {
			break
		}
		pageToken = nextPageToken
	}

	if len(got) != len(want) {
		t.Fatalf("got %d users, want %d", len(got), len(want))
	}
	for id := range want {
		if !got[id] {
			t.Fatalf("missing user %s from paginated listing", id)
		}
	}
}

func TestUserRepository_FindOrCreateByExternalIdentity_firstLoginCreatesUserAndIdentity(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	userID, err := users.FindOrCreateByExternalIdentity(ctx, "google", "google-sub-1", "alice@example.com")
	if err != nil {
		t.Fatalf("FindOrCreateByExternalIdentity: %v", err)
	}
	if userID == "" {
		t.Fatalf("expected a non-empty user id")
	}

	got, err := users.GetByID(ctx, userID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Email != "alice@example.com" {
		t.Fatalf("got.Email = %q, want %q", got.Email, "alice@example.com")
	}

	var linkedUserID, linkedEmail string
	err = pool.QueryRow(ctx,
		`SELECT user_id, email FROM user_external_identities WHERE provider = $1 AND provider_subject = $2`,
		"google", "google-sub-1",
	).Scan(&linkedUserID, &linkedEmail)
	if err != nil {
		t.Fatalf("query user_external_identities: %v", err)
	}
	if linkedUserID != userID {
		t.Fatalf("user_external_identities.user_id = %q, want %q", linkedUserID, userID)
	}
	if linkedEmail != "alice@example.com" {
		t.Fatalf("user_external_identities.email = %q, want %q", linkedEmail, "alice@example.com")
	}
}

func TestUserRepository_FindOrCreateByExternalIdentity_secondLoginReturnsSameUserWithoutDuplicating(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	firstID, err := users.FindOrCreateByExternalIdentity(ctx, "google", "google-sub-2", "bob@example.com")
	if err != nil {
		t.Fatalf("FindOrCreateByExternalIdentity (first login): %v", err)
	}

	secondID, err := users.FindOrCreateByExternalIdentity(ctx, "google", "google-sub-2", "bob@example.com")
	if err != nil {
		t.Fatalf("FindOrCreateByExternalIdentity (second login): %v", err)
	}

	if secondID != firstID {
		t.Fatalf("second login resolved to user %q, want the same user %q as the first login", secondID, firstID)
	}

	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM user_external_identities WHERE provider = $1 AND provider_subject = $2`,
		"google", "google-sub-2",
	).Scan(&count); err != nil {
		t.Fatalf("count user_external_identities: %v", err)
	}
	if count != 1 {
		t.Fatalf("user_external_identities row count = %d, want 1 (no duplicate on repeat login)", count)
	}
}

func TestUserRepository_ResolveExternalIdentity_reportsCreationOnlyOnFirstLogin(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	// Act
	firstID, firstCreated, err := users.ResolveExternalIdentity(ctx, "google", "google-sub-created", "carol@example.com")
	if err != nil {
		t.Fatalf("ResolveExternalIdentity (first login): %v", err)
	}
	secondID, secondCreated, err := users.ResolveExternalIdentity(ctx, "google", "google-sub-created", "carol@example.com")
	if err != nil {
		t.Fatalf("ResolveExternalIdentity (second login): %v", err)
	}

	// Assert
	if !firstCreated {
		t.Fatalf("first login created = false, want true (the User was JIT-provisioned)")
	}
	if secondCreated {
		t.Fatalf("second login created = true, want false (the User already existed)")
	}
	if secondID != firstID {
		t.Fatalf("second login resolved to user %q, want the same user %q", secondID, firstID)
	}
}

func TestUserRepository_FindOrCreateByExternalIdentity_differentProvidersSameSubjectCreateDifferentUsers(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	googleID, err := users.FindOrCreateByExternalIdentity(ctx, "google", "shared-subject", "carol@example.com")
	if err != nil {
		t.Fatalf("FindOrCreateByExternalIdentity (google): %v", err)
	}

	githubID, err := users.FindOrCreateByExternalIdentity(ctx, "github", "shared-subject", "carol@example.com")
	if err != nil {
		t.Fatalf("FindOrCreateByExternalIdentity (github): %v", err)
	}

	if googleID == githubID {
		t.Fatalf("expected different providers to JIT-provision distinct Users (design doc 3), got the same user %q for both", googleID)
	}
}

func TestUserRepository_ListNextPageTokenEmptyWhenFewerThanPageSize(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "solo@example.com").Scan(&id); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	page, nextPageToken, err := users.List(ctx, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != id {
		t.Fatalf("unexpected page: %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}

func TestUserRepository_GetByIDsReturnsOnlyTheRequestedExistingUsersOrderedByID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	ids := make([]string, 3)
	for i, email := range []string{"a@example.com", "b@example.com", "c@example.com"} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, email).Scan(&ids[i]); err != nil {
			t.Fatalf("insert fixture user: %v", err)
		}
	}
	const missingID = "00000000-0000-0000-0000-000000000099"

	got, err := users.GetByIDs(ctx, []string{ids[2], missingID, ids[0]})
	if err != nil {
		t.Fatalf("GetByIDs: %v", err)
	}

	if len(got) != 2 {
		t.Fatalf("got %d users, want 2 (the third user was not requested, the missing id has no row): %+v", len(got), got)
	}
	if got[0].ID >= got[1].ID {
		t.Fatalf("users are not ordered by id: %+v", got)
	}
	for _, u := range got {
		if u.ID != ids[0] && u.ID != ids[2] {
			t.Fatalf("unexpected user returned: %+v", u)
		}
	}
}

func TestUserRepository_GetByIDsReturnsNothingForAnEmptyIDList(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)

	got, err := users.GetByIDs(ctx, nil)
	if err != nil {
		t.Fatalf("GetByIDs: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %+v, want none", got)
	}
}

func TestUserRepository_SetDeactivatedMarksAndClearsTheUser(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	users := repo.NewUserRepository(pool)
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ('bob@example.com') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	// Act + Assert: deactivate
	if err := users.SetDeactivated(ctx, id, true); err != nil {
		t.Fatalf("SetDeactivated(true): %v", err)
	}
	got, err := users.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.DeactivatedAt == nil {
		t.Fatal("DeactivatedAt is nil after deactivating")
	}
	ids, err := users.ListDeactivatedUserIDs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != id {
		t.Fatalf("ListDeactivatedUserIDs = %v, %v; want [%s]", ids, err, id)
	}

	// Deactivating again keeps the first timestamp.
	if err := users.SetDeactivated(ctx, id, true); err != nil {
		t.Fatalf("SetDeactivated(true) again: %v", err)
	}
	again, _ := users.GetByID(ctx, id)
	if again.DeactivatedAt == nil || !again.DeactivatedAt.Equal(*got.DeactivatedAt) {
		t.Fatalf("second deactivation moved the timestamp: %v vs %v", again.DeactivatedAt, got.DeactivatedAt)
	}

	// Reactivate
	if err := users.SetDeactivated(ctx, id, false); err != nil {
		t.Fatalf("SetDeactivated(false): %v", err)
	}
	cleared, _ := users.GetByID(ctx, id)
	if cleared.DeactivatedAt != nil {
		t.Fatalf("DeactivatedAt = %v after reactivating, want nil", cleared.DeactivatedAt)
	}
}

func TestUserRepository_SetDeactivatedReturnsNotFoundForMissingUser(t *testing.T) {
	ctx := context.Background()
	users := repo.NewUserRepository(dbtest.NewPostgres(t))
	err := users.SetDeactivated(ctx, "00000000-0000-0000-0000-000000000099", true)
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}
