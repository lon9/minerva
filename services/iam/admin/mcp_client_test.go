package admin_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeMCPClientStore struct {
	owned   map[string]string // client id -> user id
	expired []string
	deleted []string

	// batches, when set, is what successive ListExpired calls return.
	batches [][]string
	listed  int

	gotUnconsentedBefore, gotUnusedBefore time.Time

	revoked     []string
	revokeErr   error
	purgeBefore time.Time
}

func (f *fakeMCPClientStore) Revoke(_ context.Context, userID, clientID string) error {
	if f.revokeErr != nil {
		return f.revokeErr
	}
	f.revoked = append(f.revoked, userID+"/"+clientID)
	return nil
}

func (f *fakeMCPClientStore) PurgeRevoked(_ context.Context, before time.Time) error {
	f.purgeBefore = before
	return nil
}

func (f *fakeMCPClientStore) ListByUser(_ context.Context, userID string) ([]repo.MCPClient, error) {
	var out []repo.MCPClient
	for id, owner := range f.owned {
		if owner == userID {
			out = append(out, repo.MCPClient{ClientID: id})
		}
	}
	return out, nil
}

func (f *fakeMCPClientStore) GetByUser(_ context.Context, userID, clientID string) (repo.MCPClient, error) {
	if f.owned[clientID] != userID {
		return repo.MCPClient{}, repo.ErrNotFound
	}
	return repo.MCPClient{ClientID: clientID}, nil
}

func (f *fakeMCPClientStore) ListExpired(_ context.Context, unconsentedBefore, unusedBefore time.Time, _ int) ([]string, error) {
	f.gotUnconsentedBefore, f.gotUnusedBefore = unconsentedBefore, unusedBefore
	f.listed++
	if f.batches != nil {
		if f.listed > len(f.batches) {
			return nil, nil
		}
		return f.batches[f.listed-1], nil
	}
	return f.expired, nil
}

func (f *fakeMCPClientStore) Delete(_ context.Context, clientID string) error {
	f.deleted = append(f.deleted, clientID)
	return nil
}

type fakeMCPHydra struct {
	calls     []string
	deleteErr map[string]error
	revokeErr error
}

func (f *fakeMCPHydra) RevokeClientSessions(_ context.Context, subject, clientID string) error {
	f.calls = append(f.calls, "revoke "+subject+" "+clientID)
	return f.revokeErr
}

func (f *fakeMCPHydra) DeleteClient(_ context.Context, clientID string) error {
	f.calls = append(f.calls, "delete "+clientID)
	return f.deleteErr[clientID]
}

func TestMCPClientService_DeleteRevokesThenRemovesTheClient(t *testing.T) {
	store := &fakeMCPClientStore{owned: map[string]string{"c-1": "user-1"}}
	hydra := &fakeMCPHydra{}

	err := admin.NewMCPClientService(store, hydra).Delete(context.Background(), "user-1", "c-1")

	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if want := []string{"revoke user-1 c-1", "delete c-1"}; !reflect.DeepEqual(hydra.calls, want) {
		t.Errorf("hydra calls = %v, want %v", hydra.calls, want)
	}
	if !reflect.DeepEqual(store.deleted, []string{"c-1"}) {
		t.Errorf("deleted = %v", store.deleted)
	}
}

func TestMCPClientService_DeleteOfAnotherUsersClientIsNotFound(t *testing.T) {
	store := &fakeMCPClientStore{owned: map[string]string{"c-1": "user-1"}}
	hydra := &fakeMCPHydra{}

	err := admin.NewMCPClientService(store, hydra).Delete(context.Background(), "user-2", "c-1")

	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("Delete = %v, want ErrNotFound", err)
	}
	if len(hydra.calls) != 0 || len(store.deleted) != 0 {
		t.Errorf("something was removed: %v %v", hydra.calls, store.deleted)
	}
}

func TestMCPClientService_DeleteKeepsTheRecordWhenHydraFails(t *testing.T) {
	cases := map[string]*fakeMCPHydra{
		"revoke": {revokeErr: errors.New("hydra down")},
		"delete": {deleteErr: map[string]error{"c-1": errors.New("hydra down")}},
	}
	for name, hydra := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeMCPClientStore{owned: map[string]string{"c-1": "user-1"}}

			err := admin.NewMCPClientService(store, hydra).Delete(context.Background(), "user-1", "c-1")

			if err == nil || len(store.deleted) != 0 {
				t.Errorf("err = %v, deleted = %v; want an error and the record kept for a retry", err, store.deleted)
			}
		})
	}
}

func TestMCPClientService_ReapExpired(t *testing.T) {
	store := &fakeMCPClientStore{expired: []string{"gone-from-hydra", "failing", "idle"}}
	hydra := &fakeMCPHydra{deleteErr: map[string]error{
		"gone-from-hydra": hydralogin.ErrClientNotFound,
		"failing":         errors.New("hydra down"),
	}}
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

	n, err := admin.NewMCPClientService(store, hydra).ReapExpired(context.Background(), now)

	if err == nil {
		t.Error("want the failure reported")
	}
	if n != 2 || !reflect.DeepEqual(store.deleted, []string{"gone-from-hydra", "idle"}) {
		t.Errorf("n = %d, deleted = %v", n, store.deleted)
	}
	if !store.gotUnconsentedBefore.Equal(now.Add(-24*time.Hour)) || !store.gotUnusedBefore.Equal(now.Add(-30*24*time.Hour)) {
		t.Errorf("cutoffs = %v, %v", store.gotUnconsentedBefore, store.gotUnusedBefore)
	}
}

func batch(prefix string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return ids
}

// Registrations arrive faster than one batch a sweep, so a sweep takes batches
// until the backlog is gone.
func TestMCPClientService_ReapExpiredDrainsTheBacklog(t *testing.T) {
	store := &fakeMCPClientStore{batches: [][]string{batch("a", 100), batch("b", 100), batch("c", 3)}}

	n, err := admin.NewMCPClientService(store, &fakeMCPHydra{}).ReapExpired(context.Background(), time.Now())

	if err != nil || n != 203 || store.listed != 3 {
		t.Errorf("n = %d, listed = %d, err = %v; want 203 in 3 batches", n, store.listed, err)
	}
}

// Failed removals stay listed, so a batch that removes nothing ends the sweep.
func TestMCPClientService_ReapExpiredStopsWhenNothingCanBeRemoved(t *testing.T) {
	failing := batch("a", 100)
	store := &fakeMCPClientStore{batches: [][]string{failing, failing}}
	hydra := &fakeMCPHydra{deleteErr: map[string]error{}}
	for _, id := range failing {
		hydra.deleteErr[id] = errors.New("hydra down")
	}

	n, err := admin.NewMCPClientService(store, hydra).ReapExpired(context.Background(), time.Now())

	if err == nil || n != 0 || store.listed != 1 {
		t.Errorf("n = %d, listed = %d, err = %v; want one pass and an error", n, store.listed, err)
	}
}

func TestMCPClientService_ReapExpiredKeepsDrainingPastAFailure(t *testing.T) {
	store := &fakeMCPClientStore{batches: [][]string{batch("a", 100), batch("b", 2)}}
	hydra := &fakeMCPHydra{deleteErr: map[string]error{"a-0": errors.New("hydra down")}}

	n, err := admin.NewMCPClientService(store, hydra).ReapExpired(context.Background(), time.Now())

	if err == nil || n != 101 || store.listed != 2 {
		t.Errorf("n = %d, listed = %d, err = %v; want 101 in 2 batches and the failure reported", n, store.listed, err)
	}
}

// The stop is recorded before Hydra is asked, so it holds even when Hydra fails
// (ADR-0169).
func TestMCPClientService_DeleteStopsTheClientEvenWhenHydraFails(t *testing.T) {
	store := &fakeMCPClientStore{owned: map[string]string{"c-1": "user-1"}}
	hydra := &fakeMCPHydra{revokeErr: errors.New("hydra down")}

	err := admin.NewMCPClientService(store, hydra).Delete(context.Background(), "user-1", "c-1")

	if err == nil || !reflect.DeepEqual(store.revoked, []string{"user-1/c-1"}) {
		t.Fatalf("err = %v, revoked = %v", err, store.revoked)
	}
}

func TestMCPClientService_DeleteRemovesNothingWhenTheStopCannotBeRecorded(t *testing.T) {
	store := &fakeMCPClientStore{owned: map[string]string{"c-1": "user-1"}, revokeErr: errors.New("database down")}
	hydra := &fakeMCPHydra{}

	err := admin.NewMCPClientService(store, hydra).Delete(context.Background(), "user-1", "c-1")

	if err == nil || len(hydra.calls) != 0 || len(store.deleted) != 0 {
		t.Fatalf("err = %v, hydra = %v, deleted = %v", err, hydra.calls, store.deleted)
	}
}

// The sweep is not a user stopping an agent, and it forgets old stops.
func TestMCPClientService_ReapPurgesOldStopsAndRecordsNone(t *testing.T) {
	store := &fakeMCPClientStore{expired: []string{"c-old"}}
	now := time.Unix(10_000_000, 0)

	if _, err := admin.NewMCPClientService(store, &fakeMCPHydra{}).ReapExpired(context.Background(), now); err != nil {
		t.Fatalf("ReapExpired: %v", err)
	}

	if len(store.revoked) != 0 || !store.purgeBefore.Equal(now.Add(-8*24*time.Hour)) {
		t.Fatalf("revoked = %v, purge before = %v", store.revoked, store.purgeBefore)
	}
}
