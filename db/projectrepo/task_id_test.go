package projectrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestTaskRepository_AFixedIDIsCreatedOnce(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	proj, err := projectrepo.NewProjectRepository(pool).Create(ctx, "my-app", "user-1", "org-1")
	require.NoError(t, err)
	tasks := projectrepo.NewTaskRepository(pool)
	n := projectrepo.NewTask{ID: "0b7c2f0e-6f2b-4c55-9a0e-2b1f8f6f6a11", ProjectID: proj.ID, Description: "d", CreatedBy: "u", ExpireTime: time.Now().Add(time.Hour)}

	first, err := tasks.Create(ctx, n)
	require.NoError(t, err)
	require.Equal(t, n.ID, first.ID)
	_, err = tasks.Create(ctx, n)
	require.ErrorIs(t, err, projectrepo.ErrTaskExists)
}
