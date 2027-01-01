package repo_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

func TestPlatformOperatorRepository_IsOperatorReturnsFalseForUnregisteredUser(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "notop@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	got, err := ops.IsOperator(ctx, userID)
	if err != nil {
		t.Fatalf("IsOperator: %v", err)
	}
	if got {
		t.Fatal("expected unregistered user to not be a platform operator")
	}
}

func TestPlatformOperatorRepository_RegisterThenIsOperatorReturnsTrue(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "op@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	if err := ops.Register(ctx, userID); err != nil {
		t.Fatalf("Register: %v", err)
	}

	got, err := ops.IsOperator(ctx, userID)
	if err != nil {
		t.Fatalf("IsOperator: %v", err)
	}
	if !got {
		t.Fatal("expected registered user to be a platform operator")
	}
}

func TestPlatformOperatorRepository_RevokeRemovesOperator(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "revokeme@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}
	if err := ops.Register(ctx, userID); err != nil {
		t.Fatalf("Register: %v", err)
	}

	if err := ops.Revoke(ctx, userID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	got, err := ops.IsOperator(ctx, userID)
	if err != nil {
		t.Fatalf("IsOperator: %v", err)
	}
	if got {
		t.Fatal("expected revoked user to no longer be a platform operator")
	}
}

func TestPlatformOperatorRepository_RevokeOfUnregisteredUserIsANoop(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "neveroperator@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	if err := ops.Revoke(ctx, userID); err != nil {
		t.Fatalf("Revoke of an unregistered user should be a no-op, got: %v", err)
	}
}

func TestPlatformOperatorRepository_CountReflectsRegisteredOperators(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	before, err := ops.Count(ctx)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "countme@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}
	if err := ops.Register(ctx, userID); err != nil {
		t.Fatalf("Register: %v", err)
	}

	after, err := ops.Count(ctx)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if after != before+1 {
		t.Fatalf("Count = %d, want %d (before %d + 1 new registration)", after, before+1, before)
	}
}

func TestPlatformOperatorRepository_ListReturnsRegisteredOperators(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "listme@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}
	if err := ops.Register(ctx, userID); err != nil {
		t.Fatalf("Register: %v", err)
	}

	page, _, err := ops.List(ctx, 1000, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := false
	for _, id := range page {
		if id == userID {
			found = true
		}
	}
	if !found {
		t.Fatalf("List() = %v, want it to include registered user %q", page, userID)
	}
}

func TestPlatformOperatorRepository_RegisterIsIdempotent(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "op2@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	if err := ops.Register(ctx, userID); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := ops.Register(ctx, userID); err != nil {
		t.Fatalf("second Register (idempotent re-registration): %v", err)
	}

	got, err := ops.IsOperator(ctx, userID)
	if err != nil {
		t.Fatalf("IsOperator: %v", err)
	}
	if !got {
		t.Fatal("expected registered user to remain a platform operator after idempotent re-register")
	}
}

func TestPlatformOperatorRepository_RegisterBootstrapOnlyWhenNoOtherOperatorExists(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	ops := repo.NewPlatformOperatorRepository(pool)
	newUser := func(email string) string {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, email).Scan(&id); err != nil {
			t.Fatalf("insert fixture user: %v", err)
		}
		return id
	}
	first, second := newUser("first@example.com"), newUser("second@example.com")

	if ok, err := ops.RegisterBootstrap(ctx, first); err != nil || !ok {
		t.Fatalf("first RegisterBootstrap = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := ops.RegisterBootstrap(ctx, first); err != nil || !ok {
		t.Fatalf("repeat RegisterBootstrap by the same user = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := ops.RegisterBootstrap(ctx, second); err != nil || ok {
		t.Fatalf("RegisterBootstrap by a second user = (%v, %v), want (false, nil)", ok, err)
	}
	if isOp, _ := ops.IsOperator(ctx, second); isOp {
		t.Fatal("second user became an operator")
	}
}
