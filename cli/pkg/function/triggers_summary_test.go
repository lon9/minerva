package function

import (
	"testing"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

func TestTriggersSummary(t *testing.T) {
	trigger := func(names ...string) []*functionv1.FunctionTrigger {
		var out []*functionv1.FunctionTrigger
		for _, n := range names {
			out = append(out, &functionv1.FunctionTrigger{Name: n})
		}
		return out
	}
	cases := map[string]struct {
		fn   *functionv1.Function
		want string
	}{
		"no triggers": {&functionv1.Function{}, ""},
		"all running": {&functionv1.Function{
			Settings:        &functionv1.FunctionSettings{Triggers: trigger("a")},
			TriggerStatuses: []*functionv1.FunctionTriggerStatus{{Name: "a", State: "Running"}},
		}, "ok"},
		"not reported yet": {&functionv1.Function{Settings: &functionv1.FunctionSettings{Triggers: trigger("a")}}, "a:Pending"},
		"two failing": {&functionv1.Function{
			Settings: &functionv1.FunctionSettings{Triggers: trigger("a", "b")},
			TriggerStatuses: []*functionv1.FunctionTriggerStatus{
				{Name: "a", State: "Error"}, {Name: "b", State: "SubscriptionNotFound"},
			},
		}, "a:Error,b:SubscriptionNotFound"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := triggersSummary(tc.fn); got != tc.want {
				t.Errorf("triggersSummary = %q, want %q", got, tc.want)
			}
		})
	}
}
