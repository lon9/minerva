package secretrepo_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/workloadid"
)

func TestListByTaskReturnsOnlyTheLiveSecretsOfTheTask(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, _ := newRepo(t)
	project, task := uuid.NewString(), uuid.NewString()
	createFor := func(name, taskID string) secretrepo.Secret {
		s, err := r.Create(ctx, secretrepo.NewSecret{ID: workloadid.New(workloadid.Secret), ProjectID: project, Name: name, TaskID: taskID}, unlimited)
		if err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		return s
	}
	owned := createFor("owned", task)
	gone := createFor("gone", task)
	createFor("kept", "")
	createFor("other", uuid.NewString())
	if _, err := r.SoftDelete(ctx, project, gone.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	got, err := r.ListByTask(ctx, project, task)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != owned.ID || got[0].TaskID != task {
		t.Fatalf("got %+v, want only %s", got, owned.ID)
	}
}
