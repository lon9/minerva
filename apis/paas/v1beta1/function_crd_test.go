package v1beta1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newFunction(mutate func(*paasv1beta1.FunctionSpec)) *paasv1beta1.Function {
	f := &paasv1beta1.Function{
		Name: "fn-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.FunctionSpec{DisplayName: "thumbnailer", Name: "thumbnailer"},
	}
	if mutate != nil {
		mutate(&f.Spec)
	}
	return f
}

func newFunctionVersion(mutate func(*paasv1beta1.FunctionVersionSpec)) *paasv1beta1.FunctionVersion {
	v := &paasv1beta1.FunctionVersion{
		Name: "fnv-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.FunctionVersionSpec{
			FunctionRef: "fn-abcdefghij",
			BuildRef:    "bld-abcdefghij",
			EntryPoint:  "handler",
		},
	}
	if mutate != nil {
		mutate(&v.Spec)
	}
	return v
}

func TestFunctionCRD_appliesTheDocumentedDefaults(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	fn := newFunction(nil)

	// Act
	require.NoError(t, c.Create(context.Background(), fn))

	// Assert
	var got paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(fn), &got))
	require.Equal(t, int32(1), got.Spec.Concurrency)
	require.Equal(t, int32(30), got.Spec.TimeoutSeconds)
	require.Equal(t, int32(0), got.Spec.Scaling.MinInstances)
	require.Equal(t, int32(10), got.Spec.Scaling.MaxInstances)
	require.Equal(t, paasv1beta1.FunctionAuthIAM, got.Spec.Invocation.Auth)
}

func TestFunctionCRD_rejectsLimitsAboveTheCaps(t *testing.T) {
	cases := map[string]func(*paasv1beta1.FunctionSpec){
		"concurrency above 100": func(s *paasv1beta1.FunctionSpec) { s.Concurrency = 101 },
		"negative concurrency":  func(s *paasv1beta1.FunctionSpec) { s.Concurrency = -1 },
		"timeout above 300":     func(s *paasv1beta1.FunctionSpec) { s.TimeoutSeconds = 301 },
		"minInstances above 10": func(s *paasv1beta1.FunctionSpec) {
			s.Scaling = paasv1beta1.FunctionScaling{MinInstances: 11, MaxInstances: 20}
		},
		"maxInstances above 100": func(s *paasv1beta1.FunctionSpec) {
			s.Scaling = paasv1beta1.FunctionScaling{MaxInstances: 101}
		},
		"minInstances above maxInstances": func(s *paasv1beta1.FunctionSpec) {
			s.Scaling = paasv1beta1.FunctionScaling{MinInstances: 5, MaxInstances: 2}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newFunction(mutate)))
		})
	}
}

func TestFunctionCRD_rejectsAnInvalidName(t *testing.T) {
	cases := map[string]string{
		"uppercase":         "Thumb",
		"leading digit":     "1thumb",
		"trailing hyphen":   "thumb-",
		"underscore":        "thumb_nail",
		"longer than forty": strings.Repeat("a", 41),
		"empty":             "",
	}
	for name, slug := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newFunction(func(s *paasv1beta1.FunctionSpec) { s.Name = slug })))
		})
	}
}

func TestFunctionCRD_nameIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	fn := newFunction(nil)
	require.NoError(t, c.Create(context.Background(), fn))

	// Act
	fn.Spec.Name = "renamed"
	err := c.Update(context.Background(), fn)

	// Assert
	require.ErrorContains(t, err, "name is immutable")
}

func TestFunctionCRD_rejectsAnUnknownInvocationAuth(t *testing.T) {
	c := startCRDEnvtest(t)
	fn := newFunction(func(s *paasv1beta1.FunctionSpec) { s.Invocation.Auth = "BASIC" })

	require.Error(t, c.Create(context.Background(), fn))
}

func TestFunctionCRD_acceptsAtMostTenSchedules(t *testing.T) {
	schedules := func(n int) []paasv1beta1.FunctionSchedule {
		out := make([]paasv1beta1.FunctionSchedule, n)
		for i := range out {
			out[i] = paasv1beta1.FunctionSchedule{Name: "s" + string(rune('a'+i)), Cron: "*/5 * * * *", Method: "POST", Path: "/"}
		}
		return out
	}
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newFunction(func(s *paasv1beta1.FunctionSpec) { s.Schedules = schedules(10) })))

	over := newFunction(func(s *paasv1beta1.FunctionSpec) { s.Schedules = schedules(11) })
	over.Name = "fn-bbbbbbbbbb"
	require.Error(t, c.Create(context.Background(), over))
}

func TestFunctionCRD_rejectsSchedulesThatAreNotFiveFieldCron(t *testing.T) {
	for _, cron := range []string{"@hourly", "0 */5 * * * *", "* * * *", "TZ=Asia/Tokyo 0 * * * *"} {
		t.Run(cron, func(t *testing.T) {
			c := startCRDEnvtest(t)
			fn := newFunction(func(s *paasv1beta1.FunctionSpec) {
				s.Schedules = []paasv1beta1.FunctionSchedule{{Name: "nightly", Cron: cron, Method: "POST", Path: "/"}}
			})

			require.Error(t, c.Create(context.Background(), fn))
		})
	}
}

func newTrigger(name string) paasv1beta1.FunctionTrigger {
	return paasv1beta1.FunctionTrigger{Name: name, Type: paasv1beta1.FunctionTriggerTypePubSub, Topic: "orders", Subscription: "thumbnailer"}
}

func TestFunctionCRD_appliesTheTriggerDefaults(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	fn := newFunction(func(s *paasv1beta1.FunctionSpec) {
		s.Triggers = []paasv1beta1.FunctionTrigger{newTrigger("orders")}
	})

	// Act
	require.NoError(t, c.Create(context.Background(), fn))

	// Assert
	var got paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(fn), &got))
	require.Len(t, got.Spec.Triggers, 1)
	require.Equal(t, int32(1), got.Spec.Triggers[0].BatchSize)
	require.Equal(t, "/", got.Spec.Triggers[0].Path)
}

func TestFunctionCRD_acceptsAtMostTenTriggers(t *testing.T) {
	triggers := func(n int) []paasv1beta1.FunctionTrigger {
		out := make([]paasv1beta1.FunctionTrigger, n)
		for i := range out {
			out[i] = newTrigger("t" + string(rune('a'+i)))
		}
		return out
	}
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newFunction(func(s *paasv1beta1.FunctionSpec) { s.Triggers = triggers(10) })))

	over := newFunction(func(s *paasv1beta1.FunctionSpec) { s.Triggers = triggers(11) })
	over.Name = "fn-bbbbbbbbbb"
	require.Error(t, c.Create(context.Background(), over))
}

func TestFunctionCRD_rejectsInvalidTriggers(t *testing.T) {
	cases := map[string]func(*paasv1beta1.FunctionTrigger){
		"unknown type":           func(tr *paasv1beta1.FunctionTrigger) { tr.Type = "kafka" },
		"uppercase topic":        func(tr *paasv1beta1.FunctionTrigger) { tr.Topic = "Orders" },
		"empty subscription":     func(tr *paasv1beta1.FunctionTrigger) { tr.Subscription = "" },
		"batch size above cap":   func(tr *paasv1beta1.FunctionTrigger) { tr.BatchSize = 101 },
		"path without leading /": func(tr *paasv1beta1.FunctionTrigger) { tr.Path = "events" },
		"name longer than 40":    func(tr *paasv1beta1.FunctionTrigger) { tr.Name = strings.Repeat("a", 41) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)
			tr := newTrigger("orders")
			mutate(&tr)
			fn := newFunction(func(s *paasv1beta1.FunctionSpec) { s.Triggers = []paasv1beta1.FunctionTrigger{tr} })

			require.Error(t, c.Create(context.Background(), fn))
		})
	}
}

func TestFunctionVersionCRD_acceptsAVersionAndKeepsItsSpec(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	v := newFunctionVersion(func(s *paasv1beta1.FunctionVersionSpec) {
		s.Container.Env = []paasv1beta1.EnvVar{{Name: "LOG_LEVEL", Value: "debug"}}
	})

	// Act
	require.NoError(t, c.Create(context.Background(), v))

	// Assert
	var got paasv1beta1.FunctionVersion
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(v), &got))
	require.Equal(t, "bld-abcdefghij", got.Spec.BuildRef)
	require.Equal(t, "LOG_LEVEL", got.Spec.Container.Env[0].Name)
}

func TestFunctionVersionCRD_requiresFunctionRefAndBuildRef(t *testing.T) {
	cases := map[string]func(*paasv1beta1.FunctionVersionSpec){
		"no functionRef": func(s *paasv1beta1.FunctionVersionSpec) { s.FunctionRef = "" },
		"no buildRef":    func(s *paasv1beta1.FunctionVersionSpec) { s.BuildRef = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newFunctionVersion(mutate)))
		})
	}
}

func TestFunctionVersionCRD_specIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	v := newFunctionVersion(nil)
	require.NoError(t, c.Create(context.Background(), v))

	// Act
	v.Spec.EntryPoint = "other"
	err := c.Update(context.Background(), v)

	// Assert
	require.ErrorContains(t, err, "spec is immutable")
}
