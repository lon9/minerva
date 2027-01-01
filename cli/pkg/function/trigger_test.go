package function_test

import (
	"strings"
	"testing"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

func TestCreate_MapsTriggerFlags(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1",
		"--name", "hello", "--display-name", "Hello",
		"--trigger", "orders|orders|thumbs", "--trigger", "audit|audit|hello|20|/events")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	got := fake.created.Settings.Triggers
	if len(got) != 2 {
		t.Fatalf("triggers %+v", got)
	}
	if got[0].Name != "orders" || got[0].Topic != "orders" || got[0].Subscription != "thumbs" ||
		got[0].Type != functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_PUBSUB || got[0].BatchSize != 0 || got[0].Path != "" {
		t.Errorf("first trigger %+v", got[0])
	}
	if got[1].BatchSize != 20 || got[1].Path != "/events" {
		t.Errorf("second trigger %+v", got[1])
	}
}

func TestCreate_RejectsMalformedTrigger(t *testing.T) {
	for _, bad := range []string{"orders,orders,thumbs", "orders|orders", "a|b|c|many", "a|b|c|1|/p|extra"} {
		t.Run(bad, func(t *testing.T) {
			// Arrange
			fake := &fakeFunctionServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1",
				"--name", "hello", "--display-name", "Hello", "--trigger", bad)

			// Assert
			if err == nil || !strings.Contains(err.Error(), "--trigger") || fake.created != nil {
				t.Errorf("err=%v, want a --trigger format error and no call", err)
			}
		})
	}
}

func TestUpdate_KeepsTriggersUnlessTheFlagIsGiven(t *testing.T) {
	// Arrange
	current := &functionv1.Function{FunctionId: "fn-1", Settings: &functionv1.FunctionSettings{
		DisplayName:    "Hello",
		InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_IAM,
		Triggers:       []*functionv1.FunctionTrigger{{Name: "keep", Topic: "t", Subscription: "s"}},
	}}
	fake := &fakeFunctionServer{current: current}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "update", fnID, "--project", "p-1", "--environment", "e-1", "--timeout", "90")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if got := fake.updated.Resource.Settings.Triggers; len(got) != 1 || got[0].Name != "keep" {
		t.Errorf("triggers %+v, want the current one kept", got)
	}
}
