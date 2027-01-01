package notificationrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

func newDestination(id, scope string, projectID *string, name string) notificationrepo.Destination {
	return notificationrepo.Destination{
		ID:                 id,
		Scope:              scope,
		ProjectID:          projectID,
		Channel:            "SLACK",
		Name:               name,
		Sealed:             secretbox.Sealed{Ciphertext: []byte("ct"), Nonce: []byte("nonce"), KeyID: "k1"},
		WebhookHost:        "hooks.slack.com",
		WebhookFingerprint: "abcd",
		MinSeverity:        "INFO",
		Enabled:            true,
		CreatedBy:          "user-1",
	}
}

func strPtr(s string) *string { return &s }

func TestDestinationRepository_CreateThenGetRoundTripsTheSealedSecret(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := notificationrepo.NewDestinationRepository(pool)
	d := newDestination("d1", "PROJECT", strPtr("proj-1"), "ops")
	d.EventTypePrefixes = []string{"build.", "release."}

	// Act
	if err := repo.Create(ctx, d); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := repo.Get(ctx, "d1")

	// Assert
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if string(got.Sealed.Ciphertext) != "ct" || string(got.Sealed.Nonce) != "nonce" || got.Sealed.KeyID != "k1" {
		t.Errorf("sealed = %+v, want the stored ciphertext, nonce and key id", got.Sealed)
	}
	if len(got.EventTypePrefixes) != 2 || got.WebhookHost != "hooks.slack.com" || got.WebhookFingerprint != "abcd" {
		t.Errorf("destination = %+v", got)
	}
	if got.CreateTime.IsZero() {
		t.Error("create time must be set")
	}
}

func TestDestinationRepository_GetUnknownReturnsErrDestinationNotFound(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	repo := notificationrepo.NewDestinationRepository(pool)

	// Act
	_, err := repo.Get(context.Background(), "missing")

	// Assert
	if !errors.Is(err, notificationrepo.ErrDestinationNotFound) {
		t.Fatalf("err = %v, want ErrDestinationNotFound", err)
	}
}

func TestDestinationRepository_NameIsUniquePerScope(t *testing.T) {
	tests := []struct {
		name      string
		first     notificationrepo.Destination
		second    notificationrepo.Destination
		wantTaken bool
	}{
		{"same project, same name", newDestination("a", "PROJECT", strPtr("p1"), "ops"), newDestination("b", "PROJECT", strPtr("p1"), "ops"), true},
		{"different project, same name", newDestination("a", "PROJECT", strPtr("p1"), "ops"), newDestination("b", "PROJECT", strPtr("p2"), "ops"), false},
		{"platform, same name", newDestination("a", "PLATFORM", nil, "ops"), newDestination("b", "PLATFORM", nil, "ops"), true},
		{"platform vs project, same name", newDestination("a", "PLATFORM", nil, "ops"), newDestination("b", "PROJECT", strPtr("p1"), "ops"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ctx := context.Background()
			repo := notificationrepo.NewDestinationRepository(dbtest.NewPostgres(t))
			if err := repo.Create(ctx, tc.first); err != nil {
				t.Fatalf("create first: %v", err)
			}

			// Act
			err := repo.Create(ctx, tc.second)

			// Assert
			if got := errors.Is(err, notificationrepo.ErrDestinationNameTaken); got != tc.wantTaken {
				t.Fatalf("name taken = %v (err %v), want %v", got, err, tc.wantTaken)
			}
		})
	}
}

func TestDestinationRepository_ListFiltersByScopeAndProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := notificationrepo.NewDestinationRepository(dbtest.NewPostgres(t))
	for _, d := range []notificationrepo.Destination{
		newDestination("p1a", "PROJECT", strPtr("p1"), "a"),
		newDestination("p1b", "PROJECT", strPtr("p1"), "b"),
		newDestination("p2a", "PROJECT", strPtr("p2"), "a"),
		newDestination("plat", "PLATFORM", nil, "a"),
	} {
		if err := repo.Create(ctx, d); err != nil {
			t.Fatalf("create %s: %v", d.ID, err)
		}
	}

	// Act
	project, err1 := repo.ListByProject(ctx, "p1")
	platform, err2 := repo.ListPlatform(ctx)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("list: %v %v", err1, err2)
	}
	if len(project) != 2 {
		t.Errorf("project destinations = %d, want 2", len(project))
	}
	if len(platform) != 1 || platform[0].ID != "plat" {
		t.Errorf("platform destinations = %+v, want only plat", platform)
	}
}

func TestDestinationRepository_DeleteRemovesItsDeliveries(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	dests := notificationrepo.NewDestinationRepository(pool)
	deliveries := notificationrepo.NewDeliveryRepository(pool)
	seedProjectEvent(t, ctx, events, "e1", "p1")
	if err := dests.Create(ctx, newDestination("d1", "PROJECT", strPtr("p1"), "ops")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := deliveries.EnqueueForEvent(ctx, "e1", time.Now()); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	// Act
	err := dests.Delete(ctx, "d1")

	// Assert
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_deliveries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("deliveries = %d (err %v), want 0", n, err)
	}
}

func TestDestinationRepository_UpdateReplacesTheMutableFieldsAndLeavesTheRest(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := notificationrepo.NewDestinationRepository(pool)
	d := newDestination("d1", "PROJECT", strPtr("proj-1"), "ops")
	if err := repo.Create(ctx, d); err != nil {
		t.Fatalf("create: %v", err)
	}
	d.Name = "ops-renamed"
	d.Sealed = secretbox.Sealed{Ciphertext: []byte("ct2"), Nonce: []byte("n2"), KeyID: "k2"}
	d.WebhookHost = "discord.com"
	d.WebhookFingerprint = "…wxyz"
	d.EventTypePrefixes = []string{"build."}
	d.MinSeverity = "ERROR"
	d.Enabled = false
	d.DisabledReason = "too many failures"
	d.ConsecutiveFailures = 5
	d.Channel = "DISCORD"        // not mutable
	d.CreatedBy = "someone-else" // not mutable

	// Act
	err := updateDestinationCurrent(ctx, repo, d)
	got, getErr := repo.Get(ctx, "d1")

	// Assert
	if err != nil || getErr != nil {
		t.Fatalf("update: %v, get: %v", err, getErr)
	}
	if got.Name != "ops-renamed" || got.MinSeverity != "ERROR" || got.Enabled || got.DisabledReason != "too many failures" || got.ConsecutiveFailures != 5 {
		t.Errorf("mutable fields not stored: %+v", got)
	}
	if got.Sealed.KeyID != "k2" || got.WebhookHost != "discord.com" || got.WebhookFingerprint != "…wxyz" || len(got.EventTypePrefixes) != 1 {
		t.Errorf("secret / filters not stored: %+v", got)
	}
	if got.Channel != "SLACK" || got.CreatedBy != "user-1" || got.Scope != "PROJECT" {
		t.Errorf("immutable fields changed: %+v", got)
	}
	if !got.UpdateTime.After(got.CreateTime) && !got.UpdateTime.Equal(got.CreateTime) {
		t.Errorf("update_time %v before create_time %v", got.UpdateTime, got.CreateTime)
	}
}

func TestDestinationRepository_UpdateReportsUnknownIDAndDuplicateName(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := notificationrepo.NewDestinationRepository(pool)
	for _, d := range []notificationrepo.Destination{
		newDestination("d1", "PROJECT", strPtr("proj-1"), "a"),
		newDestination("d2", "PROJECT", strPtr("proj-1"), "b"),
	} {
		if err := repo.Create(ctx, d); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	// Act
	missing := updateDestinationCurrent(ctx, repo, newDestination("nope", "PROJECT", strPtr("proj-1"), "x"))
	renamed := newDestination("d2", "PROJECT", strPtr("proj-1"), "a")
	dup := updateDestinationCurrent(ctx, repo, renamed)

	// Assert
	if !errors.Is(missing, notificationrepo.ErrDestinationNotFound) {
		t.Errorf("unknown id = %v, want ErrDestinationNotFound", missing)
	}
	if !errors.Is(dup, notificationrepo.ErrDestinationNameTaken) {
		t.Errorf("duplicate name = %v, want ErrDestinationNameTaken", dup)
	}
}

// updateDestinationCurrent applies d over whatever the row currently holds.
func updateDestinationCurrent(ctx context.Context, repo *notificationrepo.DestinationRepository, d notificationrepo.Destination) error {
	current, err := repo.Get(ctx, d.ID)
	if err != nil {
		return err
	}
	return repo.Update(ctx, d, current)
}

// The values the caller's etag was checked against are part of the write.
func TestDestinationRepository_UpdateRefusesAChangedRow(t *testing.T) {
	ctx := context.Background()
	repo := notificationrepo.NewDestinationRepository(dbtest.NewPostgres(t))
	if err := repo.Create(ctx, newDestination("d1", "PROJECT", strPtr("proj-1"), "a")); err != nil {
		t.Fatalf("create: %v", err)
	}
	read, err := repo.Get(ctx, "d1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	first := read
	first.Name = "first"
	if err := repo.Update(ctx, first, read); err != nil {
		t.Fatalf("first update: %v", err)
	}

	second := read
	second.Name = "second"
	err = repo.Update(ctx, second, read)

	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("Update = %v, want etag.ErrMismatch", err)
	}
}
