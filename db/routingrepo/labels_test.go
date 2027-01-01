package routingrepo_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func TestCustomDomainRepository_CreatePersistsLabels(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	n := newDomain(uuid.New().String(), "www.example.com")
	n.Labels = managedByStackA

	created, err := r.Create(ctx, n)
	require.NoError(t, err)
	got, err := r.Get(ctx, n.ProjectID, created.ID)
	require.NoError(t, err)
	listed, _, err := r.List(ctx, routingrepo.ListFilter{ProjectID: n.ProjectID}, 10, "")
	require.NoError(t, err)

	require.Equal(t, managedByStackA, created.Labels)
	require.Equal(t, managedByStackA, got.Labels)
	require.Len(t, listed, 1)
	require.Equal(t, managedByStackA, listed[0].Labels)
}

func TestCustomDomainRepository_CreateWithoutLabelsStoresAnEmptySet(t *testing.T) {
	r := newRepo(t)

	created := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	require.Empty(t, created.Labels)
}

func TestCustomDomainRepository_UpdateLabelsReplacesTheSetAndTouchesNothingElse(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	created := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	updated, err := r.UpdateLabels(ctx, created.ProjectID, created.ID, managedByStackA, created.Labels)

	require.NoError(t, err)
	require.Equal(t, managedByStackA, updated.Labels)
	require.Equal(t, created.Hostname, updated.Hostname)
	require.Equal(t, created.State, updated.State)
	cleared, err := r.UpdateLabels(ctx, created.ProjectID, created.ID, nil, updated.Labels)
	require.NoError(t, err)
	require.Empty(t, cleared.Labels)
}

func TestCustomDomainRepository_UpdateLabelsOfAnotherProjectOrUnknownDomainIsNotFound(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	created := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	_, otherProject := r.UpdateLabels(ctx, uuid.New().String(), created.ID, managedByStackA, nil)
	_, unknown := r.UpdateLabels(ctx, created.ProjectID, uuid.New().String(), managedByStackA, nil)

	require.ErrorIs(t, otherProject, routingrepo.ErrNotFound)
	require.ErrorIs(t, unknown, routingrepo.ErrNotFound)
}

func TestCustomDomainRepository_UpdateLabelsOfADeletingOrEndedDomainIsNotFound(t *testing.T) {
	for _, to := range []string{"DELETING", "RELEASED", "EXPIRED"} {
		t.Run(to, func(t *testing.T) {
			ctx := context.Background()
			r := newRepo(t)
			created := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
			moved, err := r.TransitionState(ctx, created.ID, "PENDING_DNS", to, "", nil)
			require.NoError(t, err)
			require.True(t, moved)

			_, err = r.UpdateLabels(ctx, created.ProjectID, created.ID, managedByStackA, nil)

			require.ErrorIs(t, err, routingrepo.ErrNotFound)
		})
	}
}

// The labels the caller's etag was checked against are part of the write.
func TestCustomDomainRepository_UpdateLabelsRefusesChangedLabels(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	created := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	_, err := r.UpdateLabels(ctx, created.ProjectID, created.ID, managedByStackA, nil)
	require.NoError(t, err)

	_, err = r.UpdateLabels(ctx, created.ProjectID, created.ID, nil, nil)

	require.ErrorIs(t, err, etag.ErrMismatch)
}
