// Operator Console additions to the Playwright harness in web_console_test.go
// (docs/todo/web-console-implementation-todo.md Phase 12): a second origin serving
// web/operator-console's production build against the same real backends, plus
// Projects stuck in DELETING with a FAILED task for the operator to act on.
package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

const (
	operatorConsoleE2EHydraClientID = "operator-console-e2e"
	operatorConsoleE2EDefaultPort   = 4181

	// failedDeletionService is the service whose OnProjectDeleted always
	// reports FAILED in the seeded cascades (release/build/application/registry
	// finish DONE before it; IAM, its dependency, is held back).
	failedDeletionService = "storage"
	// stagesBeforeFailedService counts the stages that run before storage's
	// (release, build), and extraTicksAfterFailure are the ticks in which a
	// wrongly released IAM stage would run.
	stagesBeforeFailedService = 2
	extraTicksAfterFailure    = 3
	// stepBeyondBackoff moves the seed clock past the longest retry backoff
	// (one hour), so every failed task is due again on the next Tick.
	stepBeyondBackoff = 2 * time.Hour
)

// webConsoleE2EDeletingProject is served in the fixtures so the Operator
// Console spec can find the Projects the harness left in DELETING.
type webConsoleE2EDeletingProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// failingStorageDeleter answers OnProjectDeleted without any real service:
// storage is FAILED, everything else DONE.
type failingStorageDeleter struct{}

func (failingStorageDeleter) OnProjectDeleted(_ context.Context, endpoint, _, _ string) (project.DeletionResult, error) {
	if endpoint == failedDeletionService {
		return project.DeletionResult{Status: project.DeletionFailed, Reason: failedDeletionService + " is down"}, nil
	}
	return project.DeletionResult{Status: project.DeletionDone}, nil
}

// seedFailedDeletionProjects creates one Project per name, requests deletion,
// and drives the real DeletionCascade past its grace period and retry budget
// on a fake clock, so each ends DELETING with storage FAILED. Nothing drives
// the cascade afterwards, so an operator's retry stays PENDING.
func seedFailedDeletionProjects(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	organizationID string,
	names ...string,
) []webConsoleE2EDeletingProject {
	t.Helper()

	projects := projectrepo.NewProjectRepository(pool)
	requestedAt := time.Now().UTC()
	now := requestedAt.Add(project.DeletionGracePeriod + time.Minute)
	cascade := project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects:    projects,
		Tasks:       projectrepo.NewDeletionTaskRepository(pool),
		Registry:    cascadeRegistry{},
		Enablements: projectrepo.NewServiceEnablementRepository(pool),
		Deleter:     failingStorageDeleter{},
		Locker:      projectrepo.NewDeletionLocker(pool),
		Now:         func() time.Time { return now },
	})

	seeded := make([]webConsoleE2EDeletingProject, 0, len(names))
	for _, name := range names {
		created, err := projects.Create(ctx, name, "operator-e2e-seed", organizationID)
		if err != nil {
			t.Fatalf("seed deleting project %q: %v", name, err)
		}
		if err := projects.RequestDeletion(ctx, created.ID, requestedAt); err != nil {
			t.Fatalf("request deletion of %q: %v", name, err)
		}
		seeded = append(seeded, webConsoleE2EDeletingProject{ID: created.ID, Name: name})
	}

	for range stagesBeforeFailedService + project.MaxDeletionAttempts + extraTicksAfterFailure {
		if err := cascade.Tick(ctx); err != nil {
			t.Fatalf("seed cascade Tick: %v", err)
		}
		now = now.Add(stepBeyondBackoff)
	}
	return seeded
}

// stageOperatorConsoleDist copies web/operator-console's built dist and writes
// its runtime config.json (which, unlike Tenant Console's, also requires
// platformApiBaseUrl). Every API is same-origin on the operator origin.
func stageOperatorConsoleDist(t *testing.T, distDir, baseURL, hydraPublicURL string) string {
	t.Helper()

	staged := t.TempDir()
	if err := copyDir(distDir, staged); err != nil {
		t.Fatalf("stage operator console dist: %v", err)
	}
	body, err := json.Marshal(map[string]string{
		"hydraPublicUrl":     hydraPublicURL,
		"hydraClientId":      operatorConsoleE2EHydraClientID,
		"redirectUri":        baseURL + "/auth/callback",
		"apiBaseUrl":         "",
		"platformApiBaseUrl": "",
	})
	if err != nil {
		t.Fatalf("marshal operator console config.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(staged, "config.json"), body, 0o644); err != nil {
		t.Fatalf("write operator console config.json: %v", err)
	}
	return staged
}
