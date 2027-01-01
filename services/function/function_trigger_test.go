package function_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
)

func pubsubTrigger(name string) paasv1beta1.FunctionTrigger {
	return paasv1beta1.FunctionTrigger{
		Name: name, Type: paasv1beta1.FunctionTriggerTypePubSub, Topic: "orders", Subscription: "sub-" + name,
	}
}

func TestService_CreateFunction_ResolvesTriggerDefaults(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.Settings.Triggers = []paasv1beta1.FunctionTrigger{pubsubTrigger("orders")}

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Len(t, fn.Spec.Triggers, 1)
	require.Equal(t, int32(1), fn.Spec.Triggers[0].BatchSize)
	require.Equal(t, "/", fn.Spec.Triggers[0].Path)
}

func TestService_CreateFunction_KeepsExplicitTrigger(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	tr := pubsubTrigger("orders")
	tr.BatchSize = 20
	tr.Path = "/events"
	in.Settings.Triggers = []paasv1beta1.FunctionTrigger{tr}

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []paasv1beta1.FunctionTrigger{tr}, fn.Spec.Triggers)
}

func TestService_CreateFunction_RejectsInvalidTriggers(t *testing.T) {
	withTriggers := func(triggers ...paasv1beta1.FunctionTrigger) function.CreateInput {
		in := createInput()
		in.Settings.Triggers = triggers
		return in
	}
	withTrigger := func(mutate func(*paasv1beta1.FunctionTrigger)) function.CreateInput {
		tr := pubsubTrigger("orders")
		mutate(&tr)
		return withTriggers(tr)
	}
	many := make([]paasv1beta1.FunctionTrigger, 11)
	for i := range many {
		many[i] = pubsubTrigger(fmt.Sprintf("t%d", i))
	}
	sameName := pubsubTrigger("orders")
	sameName.Subscription = "other"
	sameSubscription := pubsubTrigger("other")
	sameSubscription.Subscription = "sub-orders"
	tests := map[string]function.CreateInput{
		"too many triggers":                withTriggers(many...),
		"duplicate trigger name":           withTriggers(pubsubTrigger("orders"), sameName),
		"two triggers on one subscription": withTriggers(pubsubTrigger("orders"), sameSubscription),
		"bad name":                         withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Name = "Orders" }),
		"name over 40 characters":          withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Name = strings.Repeat("a", 41) }),
		"unknown type":                     withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Type = "kafka" }),
		"empty type":                       withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Type = "" }),
		"uppercase topic":                  withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Topic = "Orders" }),
		"empty topic":                      withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Topic = "" }),
		"subscription with a dot":          withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Subscription = "a.b" }),
		"empty subscription":               withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Subscription = "" }),
		"negative batch size":              withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.BatchSize = -1 }),
		"batch size over limit":            withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.BatchSize = 101 }),
		"relative path":                    withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Path = "events" }),
		"path over limit":                  withTrigger(func(tr *paasv1beta1.FunctionTrigger) { tr.Path = "/" + strings.Repeat("p", 1024) }),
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
		})
	}
}

func TestServer_CreateFunction_TranslatesTriggers(t *testing.T) {
	// Arrange
	fn := sampleFunction()
	fn.Spec.Triggers = []paasv1beta1.FunctionTrigger{
		{Name: "orders", Type: paasv1beta1.FunctionTriggerTypePubSub, Topic: "orders", Subscription: "thumbs", BatchSize: 5, Path: "/events"},
	}
	ops := &fakeFunctionOps{fn: fn}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "thumbs",
		Settings: &functionv1.FunctionSettings{
			DisplayName: "thumbnailer",
			Triggers: []*functionv1.FunctionTrigger{
				{Name: "orders", Type: functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_PUBSUB, Topic: "orders", Subscription: "thumbs", BatchSize: 5, Path: "/events"},
			},
		},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, fn.Spec.Triggers, ops.gotCreate.Settings.Triggers)
	got := resp.GetSettings().GetTriggers()
	require.Len(t, got, 1)
	require.Equal(t, functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_PUBSUB, got[0].GetType())
	require.Equal(t, "thumbs", got[0].GetSubscription())
	require.Equal(t, int32(5), got[0].GetBatchSize())
	require.Equal(t, "/events", got[0].GetPath())
}

func TestServer_CreateFunction_RejectsAnUnspecifiedTriggerType(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "thumbs",
		Settings: &functionv1.FunctionSettings{
			DisplayName: "thumbnailer",
			Triggers:    []*functionv1.FunctionTrigger{{Name: "orders", Topic: "orders", Subscription: "thumbs"}},
		},
	})))

	// Assert: the zero enum must not silently become a valid type.
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}
