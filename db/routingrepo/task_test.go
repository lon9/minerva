package routingrepo_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCustomDomainRepository_ListByTaskReturnsOnlyTheTasksDomains(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	project, task := uuid.New().String(), uuid.New().String()
	owned := newDomain(project, "owned.example.com")
	owned.TaskID = task
	want := mustCreate(t, r, owned)
	mustCreate(t, r, newDomain(project, "kept.example.com"))
	elsewhere := newDomain(uuid.New().String(), "elsewhere.example.com")
	elsewhere.TaskID = task
	mustCreate(t, r, elsewhere)

	got, err := r.ListByTask(ctx, project, task)

	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, want.ID, got[0].ID)
	require.Equal(t, task, got[0].TaskID)
}
