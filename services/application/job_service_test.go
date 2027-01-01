package application_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	batchv1 "k8s.io/api/batch/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

const (
	testBuildID = "bld-aaaaaaaaaa"
	testJobID   = "job-aaaaaaaaaa"
)

func succeededBuild() *paasv1beta1.Build {
	return &paasv1beta1.Build{
		Name: testBuildID, Namespace: testNS,
		Status: paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: "registry.example.com/p/web@sha256:abc"},
	}
}

func existingJob(id string, mutate func(*paasv1beta1.JobSpec)) *paasv1beta1.Job {
	j := &paasv1beta1.Job{
		Name: id, Namespace: testNS, Labels: map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID},
		Spec: paasv1beta1.JobSpec{Name: "migrate", DisplayName: "migrate", BuildRef: testBuildID, ConcurrencyPolicy: paasv1beta1.JobConcurrencyForbid, StartingDeadlineSeconds: 60, ActiveDeadlineSeconds: 3600},
	}
	if mutate != nil {
		mutate(&j.Spec)
	}
	j.Labels[paasv1beta1.LabelName] = j.Spec.Name
	return j
}

func newJobService(c client.Client) *application.JobService {
	return application.NewJobService(c, newDirectory())
}

func jobInput(mutate func(*paasv1beta1.JobSpec)) application.JobCreateInput {
	spec := paasv1beta1.JobSpec{Name: "migrate", DisplayName: "migrate", BuildRef: testBuildID}
	if mutate != nil {
		mutate(&spec)
	}
	return application.JobCreateInput{ProjectID: testProject, EnvironmentID: testEnvID, Spec: spec}
}

func baseJobObjects() []client.Object {
	return []client.Object{readyEnvironment(testProject), succeededBuild()}
}

// --- CreateJob ---

func TestJobService_CreateJob_CreatesJobWithDefaultsInTheEnvironmentNamespace(t *testing.T) {
	// Arrange
	c := newClient(t, baseJobObjects()...)

	// Act
	job, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.Job, job.Name), "name %q", job.Name)
	require.Equal(t, testNS, job.Namespace)
	require.Equal(t, testProject, job.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, job.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, "migrate", job.Labels[paasv1beta1.LabelName])
	require.Equal(t, paasv1beta1.JobConcurrencyForbid, job.Spec.ConcurrencyPolicy)
	require.Equal(t, int32(60), job.Spec.StartingDeadlineSeconds)
	require.Equal(t, int32(3600), job.Spec.ActiveDeadlineSeconds)
	var stored paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: job.Name}, &stored))
	require.Equal(t, "migrate", stored.Spec.DisplayName)
}

func TestJobService_CreateJob_DefaultsAnEmptyDisplayNameToTheName(t *testing.T) {
	// Arrange
	c := newClient(t, baseJobObjects()...)
	in := jobInput(func(s *paasv1beta1.JobSpec) { s.DisplayName = "" })

	// Act
	job, err := newJobService(c).CreateJob(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, in.Spec.Name, job.Spec.DisplayName)
}

func TestJobService_CreateJob_EnsuresTheEnvironmentAndReportsNamespaceNotReady(t *testing.T) {
	// Arrange: no Environment CRD yet
	c := newClient(t, succeededBuild())

	// Act
	_, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
}

func TestJobService_CreateJob_RejectsInvalidInput(t *testing.T) {
	cases := map[string]func(*paasv1beta1.JobSpec){
		"empty name":               func(s *paasv1beta1.JobSpec) { s.Name = "" },
		"name with upper case":     func(s *paasv1beta1.JobSpec) { s.Name = "Migrate" },
		"name starting with digit": func(s *paasv1beta1.JobSpec) { s.Name = "1migrate" },
		"name over 40 characters":  func(s *paasv1beta1.JobSpec) { s.Name = string(make([]byte, 41)) },
		"display name too long":    func(s *paasv1beta1.JobSpec) { s.DisplayName = string(make([]byte, 129)) },
		"malformed build id":       func(s *paasv1beta1.JobSpec) { s.BuildRef = "not-a-build" },
		"malformed config ref":     func(s *paasv1beta1.JobSpec) { s.ConfigRef = "Bad_Name" },
		"descriptor schedule":      func(s *paasv1beta1.JobSpec) { s.Schedule = "@hourly" },
		"six field schedule":       func(s *paasv1beta1.JobSpec) { s.Schedule = "0 0 * * * *" },
		"timezone prefix":          func(s *paasv1beta1.JobSpec) { s.Schedule = "TZ=Asia/Tokyo 0 * * * *" },
		"out of range minute":      func(s *paasv1beta1.JobSpec) { s.Schedule = "61 * * * *" },
		"replace concurrency":      func(s *paasv1beta1.JobSpec) { s.ConcurrencyPolicy = "Replace" },
		"deadline above six hours": func(s *paasv1beta1.JobSpec) { s.ActiveDeadlineSeconds = 21601 },
		"negative deadline":        func(s *paasv1beta1.JobSpec) { s.ActiveDeadlineSeconds = -1 },
		"negative start deadline":  func(s *paasv1beta1.JobSpec) { s.StartingDeadlineSeconds = -1 },
		"backoff above six":        func(s *paasv1beta1.JobSpec) { s.BackoffLimit = 7 },
		"negative backoff":         func(s *paasv1beta1.JobSpec) { s.BackoffLimit = -1 },
		"too many command entries": func(s *paasv1beta1.JobSpec) { s.Container.Command = make([]string, 65) },
		"too many args":            func(s *paasv1beta1.JobSpec) { s.Container.Args = make([]string, 65) },
		"oversized arg": func(s *paasv1beta1.JobSpec) {
			s.Container.Args = []string{string(make([]byte, 4097))}
		},
		"oversized command entry": func(s *paasv1beta1.JobSpec) {
			s.Container.Command = []string{string(make([]byte, 4097))}
		},
		"limit below request": func(s *paasv1beta1.JobSpec) {
			s.Resources = &paasv1beta1.ResourceSpec{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")},
				Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")},
			}
		},
		"negative resource": func(s *paasv1beta1.JobSpec) {
			s.Resources = &paasv1beta1.ResourceSpec{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("-1Mi")}}
		},
		"invalid env name": func(s *paasv1beta1.JobSpec) {
			s.Container.Env = []paasv1beta1.EnvVar{{Name: "1BAD", Value: "x"}}
		},
		"reserved env name": func(s *paasv1beta1.JobSpec) {
			s.Container.Env = []paasv1beta1.EnvVar{{Name: "MINERVA_PROJECT_ID", Value: "p2"}}
		},
		"duplicate env name": func(s *paasv1beta1.JobSpec) {
			s.Container.Env = []paasv1beta1.EnvVar{{Name: "A"}, {Name: "A"}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, baseJobObjects()...)

			// Act
			_, err := newJobService(c).CreateJob(context.Background(), jobInput(mutate))

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
			var jobs paasv1beta1.JobList
			require.NoError(t, c.List(context.Background(), &jobs))
			require.Empty(t, jobs.Items)
		})
	}
}

func TestJobService_CreateJob_RejectsANameAlreadyUsedInTheEnvironment(t *testing.T) {
	// Arrange
	c := newClient(t, append(baseJobObjects(), existingJob(testJobID, nil))...)

	// Act
	_, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
	var all paasv1beta1.JobList
	require.NoError(t, c.List(context.Background(), &all))
	require.Len(t, all.Items, 1)
}

// stampingClient gives every created object a creationTimestamp, as the apiserver does; the fake
// client leaves it zero, which would make every reservation look old enough to reclaim.
func stampingClient(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.Client {
	t.Helper()
	inner := funcs.Create
	funcs.Create = func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if ts := obj.GetCreationTimestamp(); ts.IsZero() {
			obj.SetCreationTimestamp(metav1.Now())
		}
		if inner != nil {
			return inner(ctx, cl, obj, opts...)
		}
		return cl.Create(ctx, obj, opts...)
	}
	return interceptedClient(t, funcs, objs...)
}

func jobNameLease(holder string, createdAt time.Time) *coordinationv1.Lease {
	return &coordinationv1.Lease{
		Name: "name-job-migrate", Namespace: testNS, CreationTimestamp: metav1.NewTime(createdAt),
		Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder},
	}
}

func listJobs(t *testing.T, c client.Client) []paasv1beta1.Job {
	t.Helper()
	var all paasv1beta1.JobList
	require.NoError(t, c.List(context.Background(), &all))
	return all.Items
}

func TestJobService_CreateJob_ReservesTheNameWithALeaseOwnedByTheJob(t *testing.T) {
	// Arrange
	c := stampingClient(t, interceptor.Funcs{}, baseJobObjects()...)

	// Act
	job, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.NoError(t, err)
	var lease coordinationv1.Lease
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "name-job-migrate"}, &lease))
	require.Equal(t, job.Name, *lease.Spec.HolderIdentity)
	require.Len(t, lease.OwnerReferences, 1)
	require.Equal(t, job.Name, lease.OwnerReferences[0].Name)
}

func TestJobService_CreateJob_RejectsANameReservedByACreateStillInFlight(t *testing.T) {
	// Arrange: the other request reserved the name a moment ago and has not created its Job yet.
	c := stampingClient(t, interceptor.Funcs{}, append(baseJobObjects(), jobNameLease("job-bbbbbbbbbb", time.Now()))...)

	// Act
	_, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
	require.Empty(t, listJobs(t, c))
}

func TestJobService_CreateJob_TakesOverAReservationItsCreatorAbandoned(t *testing.T) {
	// Arrange: a creator died long ago between reserving the name and creating the Job.
	c := stampingClient(t, interceptor.Funcs{}, append(baseJobObjects(), jobNameLease("job-bbbbbbbbbb", time.Now().Add(-time.Hour)))...)

	// Act
	job, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.NoError(t, err)
	require.Len(t, listJobs(t, c), 1)
	var lease coordinationv1.Lease
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "name-job-migrate"}, &lease))
	require.Equal(t, job.Name, *lease.Spec.HolderIdentity)
}

func TestJobService_CreateJob_ReleasesTheReservationWhenTheJobCannotBeCreated(t *testing.T) {
	// Arrange
	c := stampingClient(t, interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*paasv1beta1.Job); ok {
			return apierrors.NewInternalError(errors.New("etcd unavailable"))
		}
		return cl.Create(ctx, obj, opts...)
	}}, baseJobObjects()...)

	// Act
	_, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.Error(t, err)
	var leases coordinationv1.LeaseList
	require.NoError(t, c.List(context.Background(), &leases))
	require.Empty(t, leases.Items, "a failed create must not keep the name")
}

func TestJobService_CreateJob_ExactlyOneConcurrentCreateOfTheSameNameSucceeds(t *testing.T) {
	// Arrange
	c := stampingClient(t, interceptor.Funcs{}, baseJobObjects()...)
	svc := newJobService(c)
	const racers = 16
	errs := make([]error, racers)
	var wg sync.WaitGroup
	start := make(chan struct{})

	// Act
	for i := range errs {
		wg.Go(func() {
			<-start
			_, errs[i] = svc.CreateJob(context.Background(), jobInput(nil))
		})
	}
	close(start)
	wg.Wait()

	// Assert
	created := 0
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, application.ErrNameTaken):
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, created)
	require.Len(t, listJobs(t, c), 1)
}

func TestJobService_CreateJob_AllowsTheSameNameInAnotherEnvironment(t *testing.T) {
	// Arrange
	other := existingJob(testJobID, nil)
	other.Namespace = "env-env-other"
	c := newClient(t, append(baseJobObjects(), other)...)

	// Act
	_, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	// Assert
	require.NoError(t, err)
}

func TestJobService_CreateJob_AcceptsAFiveFieldCronSchedule(t *testing.T) {
	c := newClient(t, baseJobObjects()...)

	job, err := newJobService(c).CreateJob(context.Background(), jobInput(func(s *paasv1beta1.JobSpec) { s.Schedule = "*/15 0-6 * * 1-5" }))

	require.NoError(t, err)
	require.Equal(t, "*/15 0-6 * * 1-5", job.Spec.Schedule)
}

func TestJobService_CreateJob_RequiresASucceededBuildInTheEnvironment(t *testing.T) {
	failed := succeededBuild()
	failed.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseFailed}
	noImage := succeededBuild()
	noImage.Status.ImageRef = ""
	cases := map[string]struct {
		objs []client.Object
		want error
	}{
		"missing build":  {[]client.Object{readyEnvironment(testProject)}, application.ErrBuildNotFound},
		"failed build":   {[]client.Object{readyEnvironment(testProject), failed}, application.ErrBuildNotSucceeded},
		"build no image": {[]client.Object{readyEnvironment(testProject), noImage}, application.ErrBuildNotSucceeded},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newJobService(newClient(t, tc.objs...)).CreateJob(context.Background(), jobInput(nil))

			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestJobService_CreateJob_RejectsEnvironmentOfAnotherProject(t *testing.T) {
	c := newClient(t, readyEnvironment("another-project"), succeededBuild())

	_, err := newJobService(c).CreateJob(context.Background(), jobInput(nil))

	require.ErrorIs(t, err, envensure.ErrProjectMismatch)
}

// --- GetJob / ListJobs ---

func TestJobService_GetJob_ReturnsJobAndHidesOtherProjects(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
	s := newJobService(c)

	got, err := s.GetJob(context.Background(), testProject, testEnvID, testJobID)

	require.NoError(t, err)
	require.Equal(t, testJobID, got.Name)
	_, err = s.GetJob(context.Background(), "other-project", testEnvID, testJobID)
	require.ErrorIs(t, err, application.ErrJobNotFound)
	_, err = s.GetJob(context.Background(), testProject, testEnvID, "job-bbbbbbbbbb")
	require.ErrorIs(t, err, application.ErrJobNotFound)
	_, err = s.GetJob(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestJobService_ListJobs_PagesInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		existingJob("job-cccccccccc", nil), existingJob("job-aaaaaaaaaa", nil), existingJob("job-bbbbbbbbbb", nil))
	s := newJobService(c)

	// Act
	first, token, err := s.ListJobs(context.Background(), testProject, testEnvID, "", 2, "")
	require.NoError(t, err)
	second, next, err := s.ListJobs(context.Background(), testProject, testEnvID, "", 2, token)
	require.NoError(t, err)

	// Assert
	require.Equal(t, []string{"job-aaaaaaaaaa", "job-bbbbbbbbbb"}, jobNames(first))
	require.Equal(t, []string{"job-cccccccccc"}, jobNames(second))
	require.Empty(t, next)
}

func TestJobService_ListJobs_ANameFilterKeepsOnlyThatJob(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		existingJob("job-aaaaaaaaaa", func(s *paasv1beta1.JobSpec) { s.Name = "alpha" }),
		existingJob("job-bbbbbbbbbb", func(s *paasv1beta1.JobSpec) { s.Name = "beta" }))
	s := newJobService(c)

	// Act
	hit, _, err := s.ListJobs(context.Background(), testProject, testEnvID, "beta", 0, "")
	miss, _, missErr := s.ListJobs(context.Background(), testProject, testEnvID, "gamma", 0, "")

	// Assert
	require.NoError(t, err)
	require.NoError(t, missErr)
	require.Equal(t, []string{"job-bbbbbbbbbb"}, jobNames(hit))
	require.Empty(t, miss)
}

func TestJobService_ListJobs_EmptyWhenTheEnvironmentCRDIsMissing(t *testing.T) {
	jobs, token, err := newJobService(newClient(t)).ListJobs(context.Background(), testProject, testEnvID, "", 0, "")

	require.NoError(t, err)
	require.Empty(t, jobs)
	require.Empty(t, token)
}

func jobNames(jobs []paasv1beta1.Job) []string {
	out := make([]string, len(jobs))
	for i := range jobs {
		out[i] = jobs[i].Name
	}
	return out
}

// --- UpdateJob ---

// jobUpdate builds an UpdateJob input that changes the given settings paths of testJobID.
func jobUpdate(settings *applicationv1.JobSettings, paths ...string) application.JobUpdateInput {
	return application.JobUpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, JobID: testJobID,
		Resource: &applicationv1.Job{Settings: settings}, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
}

func TestJobService_UpdateJob_ChangesOnlyTheMaskedSettingsAndKeepsPendingRunRequests(t *testing.T) {
	// Arrange
	existing := existingJob(testJobID, func(s *paasv1beta1.JobSpec) { s.Schedule = "0 1 * * *"; s.BackoffLimit = 2 })
	existing.Annotations = map[string]string{paasv1beta1.JobRunAnnotation("abcde12345"): "now"}
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existing)

	// Act
	got, err := updateJob(t, newJobService(c), context.Background(),
		jobUpdate(&applicationv1.JobSettings{DisplayName: "renamed", Schedule: "0 3 * * *"}, "settings.display_name", "settings.schedule"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "renamed", got.Spec.DisplayName)
	require.Equal(t, "0 3 * * *", got.Spec.Schedule)
	require.Equal(t, int32(2), got.Spec.BackoffLimit, "untouched")
	require.Equal(t, testBuildID, got.Spec.BuildRef, "untouched")
	var stored paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testJobID}, &stored))
	require.Equal(t, []string{"abcde12345"}, paasv1beta1.JobRunRequests(stored.Annotations))
}

func TestJobService_UpdateJob_ClearsAMaskedSettingThatIsUnset(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, func(s *paasv1beta1.JobSpec) { s.Schedule = "0 1 * * *" }))

	// Act
	got, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{}, "settings.schedule"))

	// Assert
	require.NoError(t, err)
	require.Empty(t, got.Spec.Schedule, "naming schedule with no value turns the schedule off")
}

func TestJobService_UpdateJob_ChecksTheBuildOnlyWhenItChanges(t *testing.T) {
	// Arrange: the stored Build is gone, e.g. garbage collected; the Job keeps working on its recorded image.
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
	s := newJobService(c)

	// Act
	_, sameBuild := updateJob(t, s, context.Background(), jobUpdate(&applicationv1.JobSettings{BackoffLimit: 1}, "settings.backoff_limit"))
	_, newBuild := updateJob(t, s, context.Background(), jobUpdate(&applicationv1.JobSettings{BuildId: "bld-zzzzzzzzzz"}, "settings.build_id"))

	// Assert
	require.NoError(t, sameBuild)
	require.ErrorIs(t, newBuild, application.ErrBuildNotFound)
}

func TestJobService_UpdateJob_ValidatesTheResultAndFindsTheJob(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
	s := newJobService(c)

	_, errInvalid := updateJob(t, s, context.Background(), jobUpdate(&applicationv1.JobSettings{BackoffLimit: 9}, "settings.backoff_limit"))
	missing := jobUpdate(&applicationv1.JobSettings{BackoffLimit: 1}, "settings.backoff_limit")
	missing.JobID = "job-zzzzzzzzzz"
	_, errMissing := updateJob(t, s, context.Background(), missing)

	require.ErrorIs(t, errInvalid, application.ErrInvalidArgument)
	require.ErrorIs(t, errMissing, application.ErrJobNotFound)
}

func TestJobService_UpdateJob_RefusesToChangeTheName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
	in := jobUpdate(&applicationv1.JobSettings{DisplayName: "x"}, "settings.display_name", "name")
	in.Resource.Name = "renamed"

	// Act
	_, err := updateJob(t, newJobService(c), context.Background(), in)

	// Assert
	require.ErrorIs(t, err, fieldmask.ErrImmutable)
	stored := getJob(t, c)
	require.Equal(t, "migrate", stored.Spec.Name)
	require.Equal(t, "migrate", stored.Spec.DisplayName, "nothing is applied when any path is refused")
}

func TestJobService_UpdateJob_AcceptsTheNameWhenItIsUnchanged(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
	in := jobUpdate(&applicationv1.JobSettings{DisplayName: "Migrate"}, "settings.display_name", "name")
	in.Resource.Name = "migrate"

	// Act
	_, err := updateJob(t, newJobService(c), context.Background(), in)

	// Assert
	require.NoError(t, err)
}

func TestJobService_UpdateJob_RejectsAMaskNamingAFieldNoCallerMaySet(t *testing.T) {
	cases := map[string][]string{
		"no mask":               nil,
		"an id":                 {"job_id"},
		"the etag":              {"etag"},
		"conditions (status)":   {"conditions"},
		"an unknown path":       {"settings.nope"},
		"bad path among good":   {"settings.schedule", "project_id"},
		"wildcard with others":  {"*", "settings.schedule"},
		"create time (status)":  {"create_time"},
		"last success (status)": {"last_success_time"},
	}
	for name, paths := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
			before := getJob(t, c).Spec

			// Act
			_, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{Schedule: "0 3 * * *"}, paths...))

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
			require.Equal(t, before, getJob(t, c).Spec)
		})
	}
}

func TestJobService_UpdateJob_ChecksTheEtag(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil))
	current := etag.FromResourceVersion(getJob(t, c).ResourceVersion)
	s := newJobService(c)
	set := func(tag string) application.JobUpdateInput {
		in := jobUpdate(&applicationv1.JobSettings{DisplayName: "Migrate"}, "settings.display_name")
		in.Resource.Etag = tag
		return in
	}

	// Act
	_, stale := updateJob(t, s, context.Background(), set("stale"))
	_, fresh := updateJob(t, s, context.Background(), set(current))
	_, omitted := s.UpdateJob(context.Background(), set(""))

	// Assert
	require.ErrorIs(t, stale, etag.ErrMismatch)
	require.NoError(t, fresh)
	require.ErrorIs(t, omitted, etag.ErrRequired)
}

func getJob(t *testing.T, c client.Client) *paasv1beta1.Job {
	t.Helper()
	var job paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testJobID}, &job))
	return &job
}

// --- DeleteJob ---

func TestJobService_DeleteJob_RemovesTheJobOnly(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil), existingJob("job-bbbbbbbbbb", nil))
	s := newJobService(c)

	require.NoError(t, s.DeleteJob(context.Background(), testProject, testEnvID, testJobID))

	var left paasv1beta1.JobList
	require.NoError(t, c.List(context.Background(), &left))
	require.Equal(t, []string{"job-bbbbbbbbbb"}, jobNames(left.Items))
	require.ErrorIs(t, s.DeleteJob(context.Background(), testProject, testEnvID, testJobID), application.ErrJobNotFound)
}

// --- RunJob ---

func TestJobService_RunJob_RecordsAnAnnotationRequestAndReturnsTheRunName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))
	s := newJobService(c)

	// Act
	name1, err1 := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "")
	name2, err2 := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "")

	// Assert: two requests, two distinct runs, nothing but annotations written
	require.NoError(t, err1)
	require.NoError(t, err2)
	require.NotEqual(t, name1, name2)
	var stored paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testJobID}, &stored))
	ids := paasv1beta1.JobRunRequests(stored.Annotations)
	require.Len(t, ids, 2)
	require.ElementsMatch(t, []string{name1, name2}, []string{paasv1beta1.JobRunName(testJobID, ids[0]), paasv1beta1.JobRunName(testJobID, ids[1])})
	var runs batchv1.JobList
	require.NoError(t, c.List(context.Background(), &runs))
	require.Empty(t, runs.Items, "application-admin never creates workloads")
}

func TestJobService_RunJob_NeedsTheBuildImageAndAnExistingJob(t *testing.T) {
	noImage := succeededBuild()
	noImage.Status.ImageRef = ""
	c := newClient(t, readyEnvironment(testProject), noImage, existingJob(testJobID, nil))
	s := newJobService(c)

	_, errNoImage := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "")
	_, errMissing := s.RunJob(context.Background(), testProject, testEnvID, "job-zzzzzzzzzz", "")

	require.ErrorIs(t, errNoImage, application.ErrBuildNotSucceeded)
	require.ErrorIs(t, errMissing, application.ErrJobNotFound)
}

// --- ListJobRuns ---

func batchRun(name, trigger string, created time.Time, mutate func(*batchv1.Job)) *batchv1.Job {
	j := &batchv1.Job{
		Name: name, Namespace: testNS, CreationTimestamp: metav1.NewTime(created),
		Labels: map[string]string{paasv1beta1.LabelJobID: testJobID, paasv1beta1.LabelJobTrigger: trigger}}
	if mutate != nil {
		mutate(j)
	}
	return j
}

func TestJobService_ListJobRuns_MapsPhaseTriggerAndTimesNewestFirst(t *testing.T) {
	// Arrange
	t0 := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	start, done := metav1.NewTime(t0.Add(time.Minute)), metav1.NewTime(t0.Add(2*time.Minute))
	running := batchRun(testJobID+"-running", paasv1beta1.JobTriggerManual, t0.Add(3*time.Hour), func(j *batchv1.Job) { j.Status.StartTime = &start })
	succeeded := batchRun(testJobID+"-ok", paasv1beta1.JobTriggerSchedule, t0.Add(2*time.Hour), func(j *batchv1.Job) {
		j.Status.StartTime, j.Status.CompletionTime = &start, &done
		j.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	})
	failed := batchRun(testJobID+"-bad", paasv1beta1.JobTriggerSchedule, t0.Add(time.Hour), func(j *batchv1.Job) {
		j.Status.Failed = 3
		j.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded"}}
	})
	other := batchRun("job-bbbbbbbbbb-x", paasv1beta1.JobTriggerManual, t0, nil)
	other.Labels[paasv1beta1.LabelJobID] = "job-bbbbbbbbbb"
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil), running, succeeded, failed, other)

	// Act
	runs, err := newJobService(c).ListJobRuns(context.Background(), testProject, testEnvID, testJobID)

	// Assert
	require.NoError(t, err)
	require.Len(t, runs, 3)
	require.Equal(t, testJobID+"-running", runs[0].Name)
	require.Equal(t, application.JobRunRunning, runs[0].Phase)
	require.Equal(t, paasv1beta1.JobTriggerManual, runs[0].Trigger)
	require.Equal(t, testJobID+"-ok", runs[1].Name)
	require.Equal(t, application.JobRunSucceeded, runs[1].Phase)
	require.True(t, runs[1].CompletionTime.Equal(done.Time))
	require.Equal(t, testJobID+"-bad", runs[2].Name)
	require.Equal(t, application.JobRunFailed, runs[2].Phase)
	require.Equal(t, int32(3), runs[2].FailedPods)
	require.Equal(t, "DeadlineExceeded", runs[2].Reason)
}

func TestJobService_ListJobRuns_NotFoundForAnUnknownJob(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))

	_, err := newJobService(c).ListJobRuns(context.Background(), testProject, testEnvID, testJobID)

	require.ErrorIs(t, err, application.ErrJobNotFound)
}

// --- review follow-ups ---

func TestJobService_CreateJob_AcceptsLimitsAtLeastTheRequests(t *testing.T) {
	c := newClient(t, baseJobObjects()...)

	_, err := newJobService(c).CreateJob(context.Background(), jobInput(func(s *paasv1beta1.JobSpec) {
		s.Resources = &paasv1beta1.ResourceSpec{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
		}
	}))

	require.NoError(t, err)
}

func TestJobService_UpdateJob_RetriesAConflictCausedByTheOrchestratorWritingTheSameObject(t *testing.T) {
	// Arrange: the first Update loses a race with a status/annotation write
	scheme := newClient(t).Scheme()
	conflicts := 1
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil)).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*paasv1beta1.Job); ok && conflicts > 0 {
				conflicts--
				return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "jobs"}, obj.GetName(), nil)
			}
			return cl.Update(ctx, obj, opts...)
		}}).Build()

	// Act
	got, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{DisplayName: "renamed"}, "settings.display_name"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "renamed", got.Spec.DisplayName)
}

func TestJobService_UpdateJob_ReportsAConflictThatKeepsHappening(t *testing.T) {
	scheme := newClient(t).Scheme()
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil)).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "jobs"}, obj.GetName(), nil)
		}}).Build()

	_, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{DisplayName: "renamed"}, "settings.display_name"))

	require.ErrorIs(t, err, application.ErrConflict)
}

func TestJobService_RunJob_RefusesWhenTooManyRequestsArePending(t *testing.T) {
	// Arrange
	job := existingJob(testJobID, nil)
	job.Annotations = map[string]string{}
	for i := range application.MaxPendingRunRequests {
		job.Annotations[paasv1beta1.JobRunAnnotation(string(rune('a'+i))+"aaaaaaaaa")] = "now"
	}
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), job)

	// Act
	_, err := newJobService(c).RunJob(context.Background(), testProject, testEnvID, testJobID, "")

	// Assert
	require.ErrorIs(t, err, application.ErrTooManyRuns)
}

func unfinishedRun(name string) *batchv1.Job {
	return batchRun(name, paasv1beta1.JobTriggerManual, time.Now(), nil)
}

func finishedRun(name string) *batchv1.Job {
	return batchRun(name, paasv1beta1.JobTriggerManual, time.Now(), func(j *batchv1.Job) {
		j.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	})
}

func TestJobService_RunJob_RefusesWhenTooManyRunsAreStillActive(t *testing.T) {
	objs := []client.Object{readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil)}
	for i := range application.MaxActiveRuns {
		objs = append(objs, unfinishedRun(testJobID+"-run"+string(rune('a'+i))))
	}

	_, err := newJobService(newClient(t, objs...)).RunJob(context.Background(), testProject, testEnvID, testJobID, "")

	require.ErrorIs(t, err, application.ErrTooManyRuns)
}

func TestJobService_RunJob_FinishedRunsDoNotCountAgainstTheLimit(t *testing.T) {
	objs := []client.Object{readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil)}
	for i := range application.MaxActiveRuns + 5 {
		objs = append(objs, finishedRun(testJobID+"-done"+string(rune('a'+i))))
	}

	_, err := newJobService(newClient(t, objs...)).RunJob(context.Background(), testProject, testEnvID, testJobID, "")

	require.NoError(t, err)
}

func stuckPod(runName string, waiting corev1.ContainerStateWaiting) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: runName + "-abcde", Namespace: testNS,
			Labels: map[string]string{batchv1.JobNameLabel: runName}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "app", State: corev1.ContainerState{Waiting: &waiting}}}},
	}
}

func TestJobService_ListJobRuns_ExplainsARunWhosePodCannotStart(t *testing.T) {
	cases := []struct {
		name       string
		waiting    corev1.ContainerStateWaiting
		wantReason string
	}{
		{"root image", corev1.ContainerStateWaiting{Reason: "CreateContainerConfigError",
			Message: "container has runAsNonRoot and image will run as root"}, "NonRootRequired"},
		{"image pull", corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "manifest unknown"}, "ImagePullFailed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			t0 := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
			runName := testJobID + "-stuck"
			run := batchRun(runName, paasv1beta1.JobTriggerManual, t0, nil)
			c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil), run, stuckPod(runName, tc.waiting))

			// Act
			runs, err := newJobService(c).ListJobRuns(context.Background(), testProject, testEnvID, testJobID)

			// Assert
			require.NoError(t, err)
			require.Len(t, runs, 1)
			require.Equal(t, application.JobRunRunning, runs[0].Phase)
			require.Equal(t, tc.wantReason, runs[0].Reason)
			require.NotEmpty(t, runs[0].Message)
		})
	}
}

func TestJobService_ListJobRuns_LeavesAHealthyRunningRunWithoutReason(t *testing.T) {
	// Arrange
	t0 := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	runName := testJobID + "-ok"
	run := batchRun(runName, paasv1beta1.JobTriggerManual, t0, nil)
	c := newClient(t, readyEnvironment(testProject), existingJob(testJobID, nil), run,
		stuckPod(runName, corev1.ContainerStateWaiting{Reason: "ContainerCreating"}))

	// Act
	runs, err := newJobService(c).ListJobRuns(context.Background(), testProject, testEnvID, testJobID)

	// Assert
	require.NoError(t, err)
	require.Empty(t, runs[0].Reason)
}
