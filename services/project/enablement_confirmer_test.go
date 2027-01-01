package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/services/project"
)

type fakePropagationStore struct {
	pending []string
	marked  map[string]int64
}

func (f *fakePropagationStore) ListPendingPropagation(context.Context, int) ([]string, error) {
	return f.pending, nil
}

func (f *fakePropagationStore) MarkPropagated(_ context.Context, projectID string, version int64, _ time.Time) error {
	f.marked[projectID] = version
	return nil
}

type fakeAppliedVersions struct {
	versions map[string]int64
	err      map[string]error
}

func (f *fakeAppliedVersions) AppliedServicesVersion(_ context.Context, projectID string) (int64, bool, error) {
	v, ok := f.versions[projectID]
	return v, ok, f.err[projectID]
}

func TestEnablementConfirmer_RelaysAndMarksWhatIAMHasApplied(t *testing.T) {
	store := &fakePropagationStore{pending: []string{"applied", "unknown", "failing"}, marked: map[string]int64{}}
	versions := &fakeAppliedVersions{versions: map[string]int64{"applied": 3}, err: map[string]error{"failing": errors.New("iam down")}}
	relays := 0
	c := project.NewEnablementConfirmer(store, versions, func(context.Context) error { relays++; return nil })

	err := c.Confirm(context.Background())

	if err == nil {
		t.Fatal("want the failed lookup reported")
	}
	if relays != 1 || len(store.marked) != 1 || store.marked["applied"] != 3 {
		t.Fatalf("relays = %d, marked = %v; want one relay and only the applied Project", relays, store.marked)
	}
}

func TestEnablementConfirmer_DoesNothingWhenNothingIsPending(t *testing.T) {
	relays := 0
	c := project.NewEnablementConfirmer(&fakePropagationStore{}, &fakeAppliedVersions{}, func(context.Context) error { relays++; return nil })

	if err := c.Confirm(context.Background()); err != nil || relays != 0 {
		t.Fatalf("err = %v, relays = %d", err, relays)
	}
}
