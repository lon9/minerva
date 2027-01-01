package trigger_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

func function(ns, name, project string, deleting bool, triggers ...paasv1beta1.FunctionTrigger) *paasv1beta1.Function {
	fn := &paasv1beta1.Function{
		Namespace: ns, Name: name, Labels: map[string]string{paasv1beta1.LabelProjectID: project},
		Spec: paasv1beta1.FunctionSpec{Triggers: triggers},
	}
	if deleting {
		now := metav1.Now()
		fn.DeletionTimestamp = &now
		fn.Finalizers = []string{"test/keep"}
	}
	return fn
}

func trigger(name string, batch int32, path string) paasv1beta1.FunctionTrigger {
	return paasv1beta1.FunctionTrigger{Name: name, Type: paasv1beta1.FunctionTriggerTypePubSub, Topic: "orders", Subscription: "sub-" + name, BatchSize: batch, Path: path}
}

func TestListSpecs_flattensTriggersAndAppliesDefaults(t *testing.T) {
	// Arrange
	scheme, err := kubeclient.NewScheme()
	require.NoError(t, err)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		function("env-1", "fn-a", "p1", false, trigger("t1", 0, ""), trigger("t2", 5, "/hook")),
		function("env-2", "fn-b", "p2", false),
		function("env-3", "fn-c", "p3", true, trigger("t1", 1, "/")),
		function("env-4", "fn-d", "", false, trigger("t1", 1, "/")),
	).Build()

	// Act
	specs, err := fntrigger.ListSpecs(context.Background(), c)

	// Assert
	require.NoError(t, err)
	require.ElementsMatch(t, []fntrigger.Spec{
		{Key: fntrigger.Key{Namespace: "env-1", Function: "fn-a", Trigger: "t1"}, ProjectID: "p1", Topic: "orders", Subscription: "sub-t1", Path: "/", BatchSize: 1},
		{Key: fntrigger.Key{Namespace: "env-1", Function: "fn-a", Trigger: "t2"}, ProjectID: "p1", Topic: "orders", Subscription: "sub-t2", Path: "/hook", BatchSize: 5},
	}, specs)
}

func TestFunctionURL_isTheInClusterServiceAddressPlusPath(t *testing.T) {
	spec := fntrigger.Spec{Key: fntrigger.Key{Namespace: "env-1", Function: "fn-a"}, Path: "/hook"}
	require.Equal(t, "http://fn-a.env-1.svc/hook", fntrigger.FunctionURL(spec))
}
