package storage_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"github.com/lon9/minerva/services/storage"
)

type cellsByName map[string]*fakeBackend

func (c cellsByName) Get(_ context.Context, name string) (storage.CellClient, error) {
	return storage.CellClient{Backend: c[name]}, nil
}

func probedNames(events chan event.GenericEvent) []string {
	var names []string
	for len(events) > 0 {
		names = append(names, (<-events).Object.GetName())
	}
	slices.Sort(names)
	return names
}

func TestCellProber_reconcilesTheBucketsOfACellWhenItsReachabilityChanges(t *testing.T) {
	inA, alsoInA, inB := existingBucket("a1", testProject), existingBucket("a2", testProject), existingBucket("b1", testProject)
	inA.Status.Cell, alsoInA.Status.Cell, inB.Status.Cell = "a", "a", "b"
	c := newClient(t, storageCell("a", 1), storageCell("b", 1), inA, alsoInA, inB)
	backends := cellsByName{"a": &fakeBackend{}, "b": &fakeBackend{}}
	events := make(chan event.GenericEvent, 10)
	p := &storage.CellProber{Reader: c, Cells: backends, Events: events}
	ctx := context.Background()

	require.NoError(t, p.Probe(ctx))
	require.Empty(t, probedNames(events), "a reachable cell needs nothing")

	backends["a"].pingErr = errors.New("connection refused")
	require.NoError(t, p.Probe(ctx))
	require.Equal(t, []string{"a1", "a2"}, probedNames(events))

	require.NoError(t, p.Probe(ctx))
	require.Empty(t, probedNames(events), "an outage that goes on is left to the reconcile backoff")

	backends["a"].pingErr = nil
	require.NoError(t, p.Probe(ctx))
	require.Equal(t, []string{"a1", "a2"}, probedNames(events), "recovery does not wait for the backoff")
}

func TestCellProber_runsOnlyOnTheLeader(t *testing.T) {
	require.True(t, (&storage.CellProber{}).NeedLeaderElection())
}
