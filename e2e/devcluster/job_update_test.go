package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/build"
)

// ADR-0130 on a real apiserver: UpdateJob takes the Kubernetes resourceVersion as its etag and
// refuses immutable changes. The Orchestrator also writes the Job (status, consumed run
// requests), so a freshly read etag can go stale before it is used.
func TestUpdateJob_RealApiserverEnforcesEtagAndImmutableName(t *testing.T) {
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
		Spec: paasv1beta1.ApplicationSpec{Name: "job-etag", DisplayName: "job-etag", Kind: paasv1beta1.ApplicationKindWeb},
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
	// build-controller is not running, so nothing would clear the Build's finalizer once the
	// Application's deletion garbage collects it.
	t.Cleanup(func() {
		ctx := context.Background()
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), b); err == nil {
			b.Finalizers = nil
			_ = c.ctrl.Update(ctx, b)
		}
	})
	b.Status.Phase = paasv1beta1.BuildPhaseSucceeded
	b.Status.ImageRef = "registry.example.test/job@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	require.NoError(t, c.ctrl.Status().Update(ctx, b))

	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := application.NewJobService(c.ctrl, dir)
	created, err := svc.CreateJob(ctx, application.JobCreateInput{
		ProjectID: projectID, EnvironmentID: environmentID,
		Spec: paasv1beta1.JobSpec{Name: "etag-job", DisplayName: "first", BuildRef: b.Name},
	})
	require.NoError(t, err)
	update := func(resource *applicationv1.Job, paths ...string) error {
		_, err := svc.UpdateJob(ctx, application.JobUpdateInput{
			ProjectID: projectID, EnvironmentID: environmentID, JobID: created.Name,
			Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
		})
		return err
	}
	read := func() *paasv1beta1.Job {
		got, err := svc.GetJob(ctx, projectID, environmentID, created.Name)
		require.NoError(t, err)
		return got
	}
	withDisplayName := func(name, etagValue string) *applicationv1.Job {
		return &applicationv1.Job{Settings: &applicationv1.JobSettings{DisplayName: name}, Etag: etagValue}
	}
	// Retry a "fresh" update on a mismatch; the stale-etag assertions below stay strict.
	updateFresh := func(build func(etag string) *applicationv1.Job, paths ...string) (usedEtag string) {
		require.Eventually(t, func() bool {
			usedEtag = etag.FromResourceVersion(read().ResourceVersion)
			err := update(build(usedEtag), paths...)
			if err != nil {
				t.Logf("retrying after: %v", err)
			}
			return err == nil
		}, 30*time.Second, 200*time.Millisecond)
		return usedEtag
	}

	// Act + Assert: a fresh etag updates and moves the etag forward.
	firstEtag := updateFresh(func(e string) *applicationv1.Job { return withDisplayName("second", e) }, "settings.display_name")
	secondEtag := etag.FromResourceVersion(read().ResourceVersion)
	require.NotEqual(t, firstEtag, secondEtag)

	// Act + Assert: the etag read before that update is now stale.
	require.ErrorIs(t, update(withDisplayName("third", firstEtag), "settings.display_name"), etag.ErrMismatch)

	// Act + Assert: renaming is refused even with a fresh etag.
	require.ErrorIs(t, update(&applicationv1.Job{Name: "renamed", Etag: secondEtag}, "name"), fieldmask.ErrImmutable)

	// Act + Assert: naming the current value is accepted (idempotent apply).
	updateFresh(func(e string) *applicationv1.Job {
		job := withDisplayName("fourth", e)
		job.Name = "etag-job"
		return job
	}, "name", "settings.display_name")

	// Assert: nothing from the refused calls leaked into the stored object.
	got := read()
	require.Equal(t, "fourth", got.Spec.DisplayName)
	require.Equal(t, "etag-job", got.Spec.Name)
}
