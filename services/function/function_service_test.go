package function_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/hostalloc"
	"github.com/lon9/minerva/pkg/workloadid"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
)

const testNS = "env-" + testEnvID

// fakeEnvironmentDirectory stands in for Project Service's GetEnvironment.
type fakeEnvironmentDirectory struct {
	envs map[string]envensure.Info // key: projectID/environmentID
}

func (f *fakeEnvironmentDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	info, ok := f.envs[projectID+"/"+environmentID]
	if !ok {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return info, nil
}

func newDirectory() *fakeEnvironmentDirectory {
	return &fakeEnvironmentDirectory{envs: map[string]envensure.Info{
		testProject + "/" + testEnvID: {ID: testEnvID, ProjectID: testProject, Name: "Production"},
	}}
}

// fakeQuota records ReserveFunctions calls. reserveErr refuses a reservation
// (positive delta); returnErr fails handing a unit back (negative delta).
type fakeQuota struct {
	deltas     []int
	reserveErr error
	returnErr  error
}

func (q *fakeQuota) ReserveFunctions(_ context.Context, _ string, delta int) error {
	q.deltas = append(q.deltas, delta)
	if delta > 0 {
		return q.reserveErr
	}
	return q.returnErr
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Function{}, &paasv1beta1.FunctionVersion{}).Build()
}

func readyEnvironment(projectID string) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: testNS,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

func existingFunction(name, fnName string) *paasv1beta1.Function {
	return &paasv1beta1.Function{
		Name: name, Namespace: testNS, Labels: map[string]string{
			paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID, paasv1beta1.LabelName: fnName,
		},
		Spec: paasv1beta1.FunctionSpec{DisplayName: "old", Name: fnName, Concurrency: 1, TimeoutSeconds: 30, Scaling: paasv1beta1.FunctionScaling{MaxInstances: 10}},
	}
}

func newService(c client.Client, opts ...function.Option) *function.Service {
	return function.NewService(c, newDirectory(), opts...)
}

func createInput() function.CreateInput {
	return function.CreateInput{ProjectID: testProject, EnvironmentID: testEnvID, Name: "thumbs", Settings: function.Settings{DisplayName: "thumbnailer"}}
}

// --- CreateFunction ---

func TestService_CreateFunction_DefaultsTheDisplayNameToTheName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.Settings.DisplayName = ""

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "thumbs", fn.Spec.DisplayName)
}

func TestService_CreateFunction_StoresTheFunctionInTheEnvironmentNamespaceWithDefaults(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.Function, fn.Name), "name %q", fn.Name)
	require.Equal(t, testNS, fn.Namespace)
	require.Equal(t, testProject, fn.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, fn.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, fn.Name, fn.Labels[paasv1beta1.LabelFunctionID])
	require.Equal(t, "thumbs", fn.Labels[paasv1beta1.LabelName])
	require.Equal(t, hostalloc.Label("thumbs", fn.Name, 0), fn.Labels[paasv1beta1.LabelHostname])
	var stored paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: fn.Name}, &stored))
	require.Equal(t, "thumbnailer", stored.Spec.DisplayName)
	require.Equal(t, "thumbs", stored.Spec.Name)
	require.Equal(t, int32(1), stored.Spec.Concurrency)
	require.Equal(t, int32(30), stored.Spec.TimeoutSeconds)
	require.Equal(t, paasv1beta1.FunctionScaling{MinInstances: 0, MaxInstances: 10}, stored.Spec.Scaling)
	require.Equal(t, paasv1beta1.FunctionAuthIAM, stored.Spec.Invocation.Auth)
	require.Empty(t, stored.Spec.ActiveVersionRef)
}

func TestService_CreateFunction_KeepsExplicitSettings(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.Settings = function.Settings{
		DisplayName: "x", Concurrency: 8, TimeoutSeconds: 120,
		Scaling:        paasv1beta1.FunctionScaling{MinInstances: 2, MaxInstances: 20},
		InvocationAuth: paasv1beta1.FunctionAuthPublic,
		Schedules:      []paasv1beta1.FunctionSchedule{{Name: "nightly", Cron: "*/5 * * * *", Method: "POST", Path: "/run"}},
	}

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(8), fn.Spec.Concurrency)
	require.Equal(t, int32(120), fn.Spec.TimeoutSeconds)
	require.Equal(t, paasv1beta1.FunctionScaling{MinInstances: 2, MaxInstances: 20}, fn.Spec.Scaling)
	require.Equal(t, paasv1beta1.FunctionAuthPublic, fn.Spec.Invocation.Auth)
	require.Len(t, fn.Spec.Schedules, 1)
}

func TestService_CreateFunction_EnsuresEnvironmentCRDAndReportsNamespaceNotReady(t *testing.T) {
	// Arrange: no Environment CRD yet, so the Orchestrator has not created the Namespace.
	c := newClient(t)
	quota := &fakeQuota{}

	// Act
	_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

	// Assert: the CRD was ensured, the caller is told to retry, and no quota was taken.
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env))
	require.Equal(t, testProject, env.Spec.ProjectID)
	require.Empty(t, quota.deltas)
}

func TestService_CreateFunction_RejectsEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.ProjectID = "proj-other"

	// Act
	_, err := newService(c).CreateFunction(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestService_CreateFunction_RejectsInvalidInput(t *testing.T) {
	validSchedule := paasv1beta1.FunctionSchedule{Name: "nightly", Cron: "0 3 * * *", Method: "POST", Path: "/run"}
	withSettings := func(mutate func(*function.Settings)) function.CreateInput {
		in := createInput()
		mutate(&in.Settings)
		return in
	}
	withName := func(name string) function.CreateInput {
		in := createInput()
		in.Name = name
		return in
	}
	withSchedule := func(mutate func(*paasv1beta1.FunctionSchedule)) function.CreateInput {
		bad := validSchedule
		mutate(&bad)
		return withSettings(func(s *function.Settings) { s.Schedules = []paasv1beta1.FunctionSchedule{bad} })
	}
	manySchedules := func(n int) []paasv1beta1.FunctionSchedule {
		out := make([]paasv1beta1.FunctionSchedule, n)
		for i := range out {
			out[i] = paasv1beta1.FunctionSchedule{Name: fmt.Sprintf("s%d", i), Cron: "0 3 * * *", Method: "GET", Path: "/"}
		}
		return out
	}
	tests := map[string]function.CreateInput{
		"empty project":          {EnvironmentID: testEnvID, Name: "thumbs", Settings: function.Settings{DisplayName: "x"}},
		"malformed environment":  {ProjectID: testProject, EnvironmentID: "bad id!", Name: "thumbs", Settings: function.Settings{DisplayName: "x"}},
		"empty name":             withName(""),
		"uppercase name":         withName("Thumbs"),
		"leading digit name":     withName("1fn"),
		"underscore name":        withName("my_fn"),
		"trailing hyphen name":   withName("fn-"),
		"too long name":          withName(strings.Repeat("a", 41)),
		"too long display name":  withSettings(func(s *function.Settings) { s.DisplayName = strings.Repeat("x", 129) }),
		"negative concurrency":   withSettings(func(s *function.Settings) { s.Concurrency = -1 }),
		"concurrency over limit": withSettings(func(s *function.Settings) { s.Concurrency = 101 }),
		"negative timeout":       withSettings(func(s *function.Settings) { s.TimeoutSeconds = -1 }),
		"timeout over limit":     withSettings(func(s *function.Settings) { s.TimeoutSeconds = 301 }),
		"min over limit": withSettings(func(s *function.Settings) {
			s.Scaling = paasv1beta1.FunctionScaling{MinInstances: 11, MaxInstances: 50}
		}),
		"max over limit":          withSettings(func(s *function.Settings) { s.Scaling.MaxInstances = 101 }),
		"min above max":           withSettings(func(s *function.Settings) { s.Scaling = paasv1beta1.FunctionScaling{MinInstances: 5, MaxInstances: 3} }),
		"unknown invocation auth": withSettings(func(s *function.Settings) { s.InvocationAuth = "BASIC" }),
		"too many schedules":      withSettings(func(s *function.Settings) { s.Schedules = manySchedules(11) }),
		"duplicate schedule name": withSettings(func(s *function.Settings) {
			s.Schedules = []paasv1beta1.FunctionSchedule{validSchedule, validSchedule}
		}),
		"schedule bad name":        withSchedule(func(sc *paasv1beta1.FunctionSchedule) { sc.Name = "Nightly" }),
		"schedule four field cron": withSchedule(func(sc *paasv1beta1.FunctionSchedule) { sc.Cron = "* * * *" }),
		"schedule six field cron":  withSchedule(func(sc *paasv1beta1.FunctionSchedule) { sc.Cron = "* * * * * *" }),
		"schedule bad method":      withSchedule(func(sc *paasv1beta1.FunctionSchedule) { sc.Method = "TRACE" }),
		"schedule relative path":   withSchedule(func(sc *paasv1beta1.FunctionSchedule) { sc.Path = "run" }),
		"schedule too many headers": withSchedule(func(sc *paasv1beta1.FunctionSchedule) {
			sc.Headers = map[string]string{}
			for i := range 17 {
				sc.Headers[fmt.Sprintf("X-H%d", i)] = "v"
			}
		}),
		"schedule body too long": withSchedule(func(sc *paasv1beta1.FunctionSchedule) { sc.Body = strings.Repeat("b", 4097) }),
		"schedule header name that is not a token": withSchedule(func(sc *paasv1beta1.FunctionSchedule) {
			sc.Headers = map[string]string{"X Bad:": "v"}
		}),
		"schedule header value with a line break": withSchedule(func(sc *paasv1beta1.FunctionSchedule) {
			sc.Headers = map[string]string{"X-Ok": "v\r\nX-Injected: 1"}
		}),
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))
			quota := &fakeQuota{}

			// Act
			_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), in)

			// Assert: refused before anything is reserved or written.
			require.ErrorIs(t, err, function.ErrInvalidArgument)
			require.Empty(t, quota.deltas)
			var list paasv1beta1.FunctionList
			require.NoError(t, c.List(context.Background(), &list))
			require.Empty(t, list.Items)
		})
	}
}

func TestService_CreateFunction_AcceptsNameOfMaxLength(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.Name = strings.Repeat("a", 40)

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.LessOrEqual(t, len(fn.Labels[paasv1beta1.LabelHostname]), 63)
}

func TestService_CreateFunction_RejectsANameAlreadyUsedInTheEnvironment(t *testing.T) {
	tests := map[string]client.Object{
		"by a function": existingFunction("fn-existing", "thumbs"),
		"by a web application": &paasv1beta1.Application{
			Name: "app-existing", Namespace: testNS,
			Spec: paasv1beta1.ApplicationSpec{DisplayName: "web", Name: "thumbs"},
		},
	}
	for name, holder := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), holder)
			quota := &fakeQuota{}

			// Act
			_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

			// Assert
			require.ErrorIs(t, err, function.ErrNameTaken)
			require.Empty(t, quota.deltas, "no quota may be taken for a refused create")
		})
	}
}

func TestService_CreateFunction_AllowsTheSameNameInAnotherEnvironment(t *testing.T) {
	// Arrange
	other := existingFunction("fn-existing", "thumbs")
	other.Namespace = "env-other"
	c := newClient(t, readyEnvironment(testProject), other)

	// Act
	_, err := newService(c).CreateFunction(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
}

func TestService_CreateFunction_RecomputesTheHostnameWhenAnotherWorkloadHoldsIt(t *testing.T) {
	// Arrange: a Function in another Environment holds the attempt-0 label this ID would get.
	id := workloadid.New(workloadid.Function)
	holder := existingFunction("fn-holder", "thumbs")
	holder.Namespace = "env-other"
	holder.Labels = map[string]string{paasv1beta1.LabelHostname: hostalloc.Label("thumbs", id, 0)}
	c := newClient(t, readyEnvironment(testProject), holder)
	s := newService(c, function.WithIDGenerator(func() string { return id }))

	// Act
	fn, err := s.CreateFunction(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, hostalloc.Label("thumbs", id, 1), fn.Labels[paasv1beta1.LabelHostname])
}

func TestService_CreateFunction_ReservesOneQuotaUnit(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{}

	// Act
	_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{1}, quota.deltas)
}

func TestService_CreateFunction_RefusedQuotaCreatesNothing(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{reserveErr: function.ErrQuotaExceeded}

	// Act
	_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

	// Assert
	require.ErrorIs(t, err, function.ErrQuotaExceeded)
	var list paasv1beta1.FunctionList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

// --- GetFunction / ListFunctions ---

func TestService_GetFunction_ReturnsTheFunction(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

	// Act
	fn, err := newService(c).GetFunction(context.Background(), testProject, testEnvID, testFunction)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testFunction, fn.Name)
}

func TestService_GetFunction_HidesWhatIsNotReachable(t *testing.T) {
	tests := map[string]struct {
		objs      []client.Object
		projectID string
		id        string
		want      error
	}{
		"missing function":             {objs: []client.Object{readyEnvironment(testProject)}, projectID: testProject, id: testFunction, want: function.ErrFunctionNotFound},
		"environment of other project": {objs: []client.Object{readyEnvironment(testProject), existingFunction(testFunction, "a")}, projectID: "proj-other", id: testFunction, want: function.ErrFunctionNotFound},
		"no environment CRD":           {projectID: testProject, id: testFunction, want: function.ErrFunctionNotFound},
		"malformed function id":        {objs: []client.Object{readyEnvironment(testProject)}, projectID: testProject, id: "app-aaaaaaaaaa", want: function.ErrInvalidArgument},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, tt.objs...)

			// Act
			_, err := function.NewService(c, newDirectory()).GetFunction(context.Background(), tt.projectID, testEnvID, tt.id)

			// Assert
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestService_ListFunctions_PagesInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		existingFunction("fn-cccccccccc", "c"), existingFunction("fn-aaaaaaaaaa", "a"), existingFunction("fn-bbbbbbbbbb", "b"))
	s := newService(c)

	// Act
	first, token, err := s.ListFunctions(context.Background(), testProject, testEnvID, "", 2, "")
	require.NoError(t, err)
	second, nextToken, err := s.ListFunctions(context.Background(), testProject, testEnvID, "", 2, token)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"fn-aaaaaaaaaa", "fn-bbbbbbbbbb"}, []string{first[0].Name, first[1].Name})
	require.NotEmpty(t, token)
	require.Len(t, second, 1)
	require.Equal(t, "fn-cccccccccc", second[0].Name)
	require.Empty(t, nextToken)
}

func TestService_ListFunctions_NoEnvironmentCRDMeansNoFunctions(t *testing.T) {
	// Arrange
	c := newClient(t)

	// Act
	fns, token, err := newService(c).ListFunctions(context.Background(), testProject, testEnvID, "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, fns)
	require.Empty(t, token)
}

func TestService_ListFunctions_EnvironmentOfAnotherProjectIsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	_, _, err := newService(c).ListFunctions(context.Background(), "proj-other", testEnvID, "", 0, "")

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestService_ListFunctions_RejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	_, _, err := newService(c).ListFunctions(context.Background(), testProject, testEnvID, "", 0, "%%%")

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
}

// --- UpdateFunction ---

func updateInput(resource *functionv1.Function, paths ...string) function.UpdateInput {
	return function.UpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, FunctionID: testFunction,
		Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
}

func TestService_UpdateFunction_ChangesOnlyMaskedSettingsAndKeepsNameAndActiveVersion(t *testing.T) {
	// Arrange
	existing := existingFunction(testFunction, "thumbs")
	existing.Spec.ActiveVersionRef = testVersion
	existing.Spec.Schedules = []paasv1beta1.FunctionSchedule{{Name: "old", Cron: "0 3 * * *", Method: "GET", Path: "/"}}
	c := newClient(t, readyEnvironment(testProject), existing)
	resource := &functionv1.Function{Settings: &functionv1.FunctionSettings{
		DisplayName: "renamed", Concurrency: 5, InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC,
	}}

	// Act
	fn, err := updateFunction(t, newService(c), context.Background(),
		updateInput(resource, "settings.display_name", "settings.concurrency", "settings.invocation_auth"))

	// Assert
	require.NoError(t, err)
	var stored paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &stored))
	require.Equal(t, "renamed", stored.Spec.DisplayName)
	require.Equal(t, int32(5), stored.Spec.Concurrency)
	require.Equal(t, int32(30), stored.Spec.TimeoutSeconds, "an unmasked setting is kept")
	require.Equal(t, paasv1beta1.FunctionAuthPublic, stored.Spec.Invocation.Auth)
	require.Len(t, stored.Spec.Schedules, 1, "an unmasked list is kept")
	require.Equal(t, "thumbs", stored.Spec.Name)
	require.Equal(t, testVersion, stored.Spec.ActiveVersionRef)
	require.Equal(t, "renamed", fn.Spec.DisplayName)
}

func TestService_UpdateFunction_RetriesAConflictCausedByTheOrchestratorWritingTheSameObject(t *testing.T) {
	// Arrange: the first Update loses a race with the Orchestrator's status write
	conflicts := 1
	c := fake.NewClientBuilder().WithScheme(newClient(t).Scheme()).
		WithObjects(readyEnvironment(testProject), existingFunction(testFunction, "thumbs")).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*paasv1beta1.Function); ok && conflicts > 0 {
				conflicts--
				return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "functions"}, obj.GetName(), nil)
			}
			return cl.Update(ctx, obj, opts...)
		}}).Build()

	// Act: an empty etag asks for an unconditional update
	fn, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Settings: &functionv1.FunctionSettings{DisplayName: "renamed"}}, "settings.display_name"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "renamed", fn.Spec.DisplayName)
}

func TestService_UpdateFunction_ReportsAConflictThatKeepsHappening(t *testing.T) {
	// Arrange
	c := fake.NewClientBuilder().WithScheme(newClient(t).Scheme()).
		WithObjects(readyEnvironment(testProject), existingFunction(testFunction, "thumbs")).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "functions"}, obj.GetName(), nil)
		}}).Build()

	// Act
	_, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Settings: &functionv1.FunctionSettings{DisplayName: "renamed"}}, "settings.display_name"))

	// Assert
	require.ErrorIs(t, err, function.ErrConflict)
}

func TestService_UpdateFunction_MaskedListIsReplacedAsAWhole(t *testing.T) {
	// Arrange
	existing := existingFunction(testFunction, "thumbs")
	existing.Spec.Schedules = []paasv1beta1.FunctionSchedule{{Name: "old", Cron: "0 3 * * *", Method: "GET", Path: "/"}}
	c := newClient(t, readyEnvironment(testProject), existing)

	// Act: the mask names schedules, the resource has none.
	_, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Settings: &functionv1.FunctionSettings{}}, "settings.schedules"))

	// Assert
	require.NoError(t, err)
	var stored paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &stored))
	require.Empty(t, stored.Spec.Schedules)
	require.Equal(t, int32(1), stored.Spec.Concurrency, "other settings are kept")
}

func TestService_UpdateFunction_RejectsInvalidMaskedValue(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

	// Act
	_, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Settings: &functionv1.FunctionSettings{TimeoutSeconds: 999}}, "settings.timeout_seconds"))

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
}

func TestService_UpdateFunction_RejectsUnknownOrNonUpdatablePaths(t *testing.T) {
	for _, path := range []string{"nope", "function_id", "hostname", "active_version_ref", "settings.nope"} {
		t.Run(path, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

			// Act
			_, err := updateFunction(t, newService(c), context.Background(), updateInput(&functionv1.Function{}, path))

			// Assert
			require.ErrorIs(t, err, function.ErrInvalidArgument)
		})
	}
}

func TestService_UpdateFunction_RejectsAnEmptyMask(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

	// Act
	_, err := updateFunction(t, newService(c), context.Background(), updateInput(&functionv1.Function{}))

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
}

func TestService_UpdateFunction_RefusesToChangeTheName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

	// Act
	_, err := updateFunction(t, newService(c), context.Background(), updateInput(&functionv1.Function{Name: "other"}, "name"))

	// Assert
	require.ErrorIs(t, err, fieldmask.ErrImmutable)
}

func TestService_UpdateFunction_AcceptsTheCurrentNameInTheMask(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))
	resource := &functionv1.Function{Name: "thumbs", Settings: &functionv1.FunctionSettings{DisplayName: "renamed"}}

	// Act
	_, err := updateFunction(t, newService(c), context.Background(), updateInput(resource, "name", "settings.display_name"))

	// Assert
	require.NoError(t, err)
}

func TestService_UpdateFunction_EtagGuardsAgainstConcurrentChanges(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))
	s := newService(c)
	got, err := s.GetFunction(context.Background(), testProject, testEnvID, testFunction)
	require.NoError(t, err)
	read := etag.FromResourceVersion(got.ResourceVersion)
	settings := &functionv1.FunctionSettings{DisplayName: "first"}
	_, err = updateFunction(t, s, context.Background(), updateInput(&functionv1.Function{Etag: read, Settings: settings}, "settings.display_name"))
	require.NoError(t, err, "the etag read last matches")

	// Act: the same, now stale, etag again.
	_, err = updateFunction(t, s, context.Background(),
		updateInput(&functionv1.Function{Etag: read, Settings: &functionv1.FunctionSettings{DisplayName: "second"}}, "settings.display_name"))

	// Assert
	require.ErrorIs(t, err, etag.ErrMismatch)
	var stored paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &stored))
	require.Equal(t, "first", stored.Spec.DisplayName)
}

func TestService_UpdateFunction_MissingFunctionIsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	_, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Settings: &functionv1.FunctionSettings{DisplayName: "x"}}, "settings.display_name"))

	// Assert
	require.ErrorIs(t, err, function.ErrFunctionNotFound)
}

func TestService_ListFunctions_FiltersByName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction("fn-aaaaaaaaaa", "a"), existingFunction("fn-bbbbbbbbbb", "b"))

	// Act
	fns, _, err := newService(c).ListFunctions(context.Background(), testProject, testEnvID, "b", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, fns, 1)
	require.Equal(t, "fn-bbbbbbbbbb", fns[0].Name)
}

// --- DeleteFunction ---

func TestService_DeleteFunction_RemovesTheFunctionAndReturnsTheQuotaUnit(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))
	quota := &fakeQuota{}

	// Act
	err := newService(c, function.WithQuota(quota)).DeleteFunction(context.Background(), testProject, testEnvID, testFunction)

	// Assert
	require.NoError(t, err)
	var list paasv1beta1.FunctionList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items)
	require.Equal(t, []int{-1}, quota.deltas)
}

func TestService_DeleteFunction_MissingFunctionIsNotFoundAndKeepsTheQuota(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{}

	// Act
	err := newService(c, function.WithQuota(quota)).DeleteFunction(context.Background(), testProject, testEnvID, testFunction)

	// Assert
	require.ErrorIs(t, err, function.ErrFunctionNotFound)
	require.Empty(t, quota.deltas)
}

func TestService_DeleteFunction_FailedQuotaReturnDoesNotFailTheDelete(t *testing.T) {
	// Arrange: the unit cannot be handed back, but the Function is already gone.
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))
	quota := &fakeQuota{returnErr: errors.New("project service down")}

	// Act
	err := newService(c, function.WithQuota(quota)).DeleteFunction(context.Background(), testProject, testEnvID, testFunction)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{-1}, quota.deltas)
}
