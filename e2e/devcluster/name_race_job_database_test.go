package devcluster

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/database"
)

const nameRaceRacers = 8

// raceCreates runs create from nameRaceRacers goroutines released together and returns the errors.
func raceCreates(create func() error) []error {
	errs := make([]error, nameRaceRacers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range errs {
		wg.Go(func() {
			<-start
			errs[i] = create()
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// requireOneWinner asserts exactly one racer succeeded and every other saw taken.
func requireOneWinner(t *testing.T, errs []error, taken error) {
	t.Helper()
	created, lost := 0, 0
	for _, err := range errs {
		switch err {
		case nil:
			created++
		case taken:
			lost++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, created, "callers that saw success")
	require.Equal(t, nameRaceRacers-1, lost, "callers that saw the duplicate-name error")
}

// Database names are unique per Environment through the same create-then-recheck mechanism as
// Application; against a real apiserver exactly one concurrent create may win.
func TestCreateDatabase_ConcurrentSameNameYieldsExactlyOneDatabase(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.DatabaseList{}, client.Limit(1)); err != nil {
		t.Skipf("Database CRD (databases.paas.dev) is not installed: %v", err)
	}

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := database.NewService(c.ctrl, dir)
	namespace := paasv1beta1.NamespaceName(environmentID)
	t.Cleanup(func() {
		var dbs paasv1beta1.DatabaseList
		if err := c.ctrl.List(context.Background(), &dbs, client.InNamespace(namespace)); err != nil {
			return
		}
		for i := range dbs.Items {
			dbs.Items[i].Finalizers = nil
			_ = c.ctrl.Update(context.Background(), &dbs.Items[i])
			_ = c.ctrl.Delete(context.Background(), &dbs.Items[i])
		}
	})

	// Act
	errs := raceCreates(func() error {
		_, err := svc.CreateDatabase(ctx, database.CreateInput{
			ProjectID: projectID, EnvironmentID: environmentID, Name: "race-db", DisplayName: "racer",
			Plan: paasv1beta1.DatabasePlanNano, StorageGB: 1,
		})
		return err
	})

	// Assert
	requireOneWinner(t, errs, database.ErrDuplicateName)
	var dbs paasv1beta1.DatabaseList
	require.NoError(t, c.ctrl.List(ctx, &dbs, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: "race-db"}))
	// Losers delete themselves, but the Orchestrator's finalizer keeps them visible as Deleting for a moment.
	live := 0
	for _, db := range dbs.Items {
		if db.DeletionTimestamp == nil {
			live++
		}
	}
	require.Equal(t, 1, live, "Databases not being deleted with the same name")
}

func TestCreateJob_ConcurrentSameNameYieldsExactlyOneJob(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.JobList{}, client.Limit(1)); err != nil {
		t.Skipf("Job CRD (jobs.paas.dev) is not installed: %v", err)
	}

	// Arrange: a Job needs a succeeded Build; build-controller is not driven here, so mark it done.
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     projectID,
			paasv1beta1.LabelEnvironmentID: environmentID,
		},
		Spec: paasv1beta1.ApplicationSpec{Name: "job-race", DisplayName: "job-race", Kind: paasv1beta1.ApplicationKindWeb},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	t.Cleanup(func() { _ = c.ctrl.Delete(context.Background(), app) })
	b, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name,
		Source: paasv1beta1.BuildSource{
			Type: paasv1beta1.BuildSourceGit,
			Git:  &paasv1beta1.GitSource{URL: "https://git.example.test/acme/job.git", Ref: "main"},
		},
		Builder: paasv1beta1.BuilderBuildKit,
	})
	require.NoError(t, err)
	// build-controller is not running, so nothing clears the Build's finalizer on GC.
	t.Cleanup(func() {
		ctx := context.Background()
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), b); err == nil {
			b.Finalizers = nil
			_ = c.ctrl.Update(ctx, b)
		}
	})
	// Other controllers in the dev stack write the new Build too, so re-read on a conflict.
	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
			return err
		}
		b.Status.Phase = paasv1beta1.BuildPhaseSucceeded
		b.Status.ImageRef = "registry.example.test/job@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		return c.ctrl.Status().Update(ctx, b)
	}))
	t.Cleanup(func() {
		var jobs paasv1beta1.JobList
		if err := c.ctrl.List(context.Background(), &jobs, client.InNamespace(namespace)); err != nil {
			return
		}
		for i := range jobs.Items {
			jobs.Items[i].Finalizers = nil
			_ = c.ctrl.Update(context.Background(), &jobs.Items[i])
			_ = c.ctrl.Delete(context.Background(), &jobs.Items[i])
		}
	})

	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := application.NewJobService(c.ctrl, dir)

	// Act
	errs := raceCreates(func() error {
		_, err := svc.CreateJob(ctx, application.JobCreateInput{
			ProjectID: projectID, EnvironmentID: environmentID,
			Spec: paasv1beta1.JobSpec{Name: "race-job", DisplayName: "racer", BuildRef: b.Name},
		})
		return err
	})

	// Assert
	requireOneWinner(t, errs, application.ErrNameTaken)
	var jobs paasv1beta1.JobList
	require.NoError(t, c.ctrl.List(ctx, &jobs, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: "race-job"}))
	require.Len(t, jobs.Items, 1, "Jobs persisted with the same name")
}
