package function

import (
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resourcestatus"
	"github.com/lon9/minerva/pkg/workloadspec"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

func functionToProto(f *paasv1beta1.Function) *functionv1.Function {
	return &functionv1.Function{
		FunctionId:        f.Name,
		ProjectId:         f.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:     f.Labels[paasv1beta1.LabelEnvironmentID],
		Name:              f.Spec.Name,
		Settings:          settingsToProto(&f.Spec),
		ActiveVersionRef:  f.Spec.ActiveVersionRef,
		CurrentVersionRef: f.Status.CurrentVersionRef,
		Hostname:          f.Status.Hostname,
		Conditions:        conditionsToProto(f.Status.Conditions),
		Status:            functionStatus(f),
		CreateTime:        timestamppb.New(f.CreationTimestamp.Time),
		TriggerStatuses:   triggerStatusesToProto(f),
		Etag:              etag.FromResourceVersion(f.ResourceVersion),
		Labels:            managedlabel.Extract(f.Labels),
	}
}

// triggerStatusesToProto keeps the statuses of triggers still in the spec: the
// dispatcher never removes an entry, so a deleted trigger's status lingers.
func triggerStatusesToProto(f *paasv1beta1.Function) []*functionv1.FunctionTriggerStatus {
	current := make(map[string]bool, len(f.Spec.Triggers))
	for _, t := range f.Spec.Triggers {
		current[t.Name] = true
	}
	var out []*functionv1.FunctionTriggerStatus
	for _, st := range f.Status.Triggers {
		if !current[st.Name] {
			continue
		}
		p := &functionv1.FunctionTriggerStatus{
			Name: st.Name, State: string(st.State), Message: st.Message,
			LastTransitionTime: timestamppb.New(st.LastTransitionTime.Time),
		}
		if st.LastDroppedTime != nil {
			p.LastDroppedTime = timestamppb.New(st.LastDroppedTime.Time)
		}
		out = append(out, p)
	}
	return out
}

func settingsToProto(s *paasv1beta1.FunctionSpec) *functionv1.FunctionSettings {
	out := &functionv1.FunctionSettings{
		DisplayName:    s.DisplayName,
		Concurrency:    s.Concurrency,
		TimeoutSeconds: s.TimeoutSeconds,
		Scaling:        &functionv1.FunctionScaling{MinInstances: s.Scaling.MinInstances, MaxInstances: s.Scaling.MaxInstances},
		Resources:      workloadspec.ResourcesToProto(s.Resources),
		InvocationAuth: authToProto(s.Invocation.Auth),
	}
	for _, sc := range s.Schedules {
		out.Schedules = append(out.Schedules, &functionv1.FunctionSchedule{
			Name: sc.Name, Cron: sc.Cron, Method: sc.Method, Path: sc.Path, Headers: sc.Headers, Body: sc.Body,
		})
	}
	for _, tr := range s.Triggers {
		out.Triggers = append(out.Triggers, &functionv1.FunctionTrigger{
			Name: tr.Name, Type: triggerTypeToProto(tr.Type), Topic: tr.Topic, Subscription: tr.Subscription,
			BatchSize: tr.BatchSize, Path: tr.Path,
		})
	}
	return out
}

// settingsFromProto leaves defaults unresolved (zero values, UNSPECIFIED auth as
// empty) so Service applies them in one place. A malformed quantity is reported
// as ErrInvalidArgument.
func settingsFromProto(s *functionv1.FunctionSettings) (Settings, error) {
	resources, err := workloadspec.ResourcesFromProto(s.GetResources())
	if errors.Is(err, workloadspec.ErrInvalidQuantity) {
		return Settings{}, invalidArgument("%v", err)
	}
	if err != nil {
		return Settings{}, err
	}
	out := Settings{
		DisplayName:    s.GetDisplayName(),
		Concurrency:    s.GetConcurrency(),
		TimeoutSeconds: s.GetTimeoutSeconds(),
		Scaling:        paasv1beta1.FunctionScaling{MinInstances: s.GetScaling().GetMinInstances(), MaxInstances: s.GetScaling().GetMaxInstances()},
		Resources:      resources,
		InvocationAuth: authFromProto(s.GetInvocationAuth()),
	}
	for _, sc := range s.GetSchedules() {
		out.Schedules = append(out.Schedules, paasv1beta1.FunctionSchedule{
			Name: sc.GetName(), Cron: sc.GetCron(), Method: sc.GetMethod(), Path: sc.GetPath(), Headers: sc.GetHeaders(), Body: sc.GetBody(),
		})
	}
	for _, tr := range s.GetTriggers() {
		trType, ok := triggerTypeFromProto(tr.GetType())
		if !ok {
			return Settings{}, invalidArgument("trigger %q type must be PUBSUB", tr.GetName())
		}
		out.Triggers = append(out.Triggers, paasv1beta1.FunctionTrigger{
			Name: tr.GetName(), Type: trType, Topic: tr.GetTopic(), Subscription: tr.GetSubscription(),
			BatchSize: tr.GetBatchSize(), Path: tr.GetPath(),
		})
	}
	return out, nil
}

func triggerTypeToProto(t paasv1beta1.FunctionTriggerType) functionv1.FunctionTriggerType {
	if t == paasv1beta1.FunctionTriggerTypePubSub {
		return functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_PUBSUB
	}
	return functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_UNSPECIFIED
}

func triggerTypeFromProto(t functionv1.FunctionTriggerType) (paasv1beta1.FunctionTriggerType, bool) {
	if t == functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_PUBSUB {
		return paasv1beta1.FunctionTriggerTypePubSub, true
	}
	return "", false
}

func authToProto(a paasv1beta1.FunctionAuth) functionv1.FunctionAuth {
	switch a {
	case paasv1beta1.FunctionAuthIAM:
		return functionv1.FunctionAuth_FUNCTION_AUTH_IAM
	case paasv1beta1.FunctionAuthPublic:
		return functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC
	}
	return functionv1.FunctionAuth_FUNCTION_AUTH_UNSPECIFIED
}

// authFromProto leaves UNSPECIFIED empty so the service applies the IAM default.
func authFromProto(a functionv1.FunctionAuth) paasv1beta1.FunctionAuth {
	switch a {
	case functionv1.FunctionAuth_FUNCTION_AUTH_IAM:
		return paasv1beta1.FunctionAuthIAM
	case functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC:
		return paasv1beta1.FunctionAuthPublic
	}
	return ""
}

func versionToProto(v *paasv1beta1.FunctionVersion) *functionv1.FunctionVersion {
	return &functionv1.FunctionVersion{
		FunctionVersionId: v.Name,
		FunctionId:        v.Spec.FunctionRef,
		ProjectId:         v.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:     v.Labels[paasv1beta1.LabelEnvironmentID],
		BuildId:           v.Spec.BuildRef,
		EntryPoint:        v.Spec.EntryPoint,
		Container:         containerToProto(&v.Spec.Container),
		ConfigRef:         v.Spec.ConfigRef,
		Status:            versionStatus(v),
		Conditions:        conditionsToProto(v.Status.Conditions),
		CreateTime:        timestamppb.New(v.CreationTimestamp.Time),
	}
}

// functionStatus derives the common status (ADR-0136): a Function with no
// active version is settled (STOPPED/NoActiveVersion), a deleting one is
// DELETING, otherwise it follows its Degraded/Ready conditions.
func functionStatus(f *paasv1beta1.Function) *commonv1.ResourceStatus {
	switch {
	case !f.DeletionTimestamp.IsZero():
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting", "")
	case f.Spec.ActiveVersionRef == "":
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, resourcestatus.ReasonNoActiveVersion, "no FunctionVersion is active")
	}
	// The controller has not reported on the activated version yet (it may be unable to,
	// for example while Knative's webhook is down): the condition of before stays behind.
	if c := resourcestatus.Condition(f.Status.Conditions, paasv1beta1.ConditionFunctionReady); c != nil && c.Reason == resourcestatus.ReasonNoActiveVersion {
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resourcestatus.ReasonPending, "")
	}
	return resourcestatus.FromConditions(f.Status.Conditions, false)
}

// versionStatus maps a FunctionVersion's phase; the failure reason and message
// come from its Ready condition.
func versionStatus(v *paasv1beta1.FunctionVersion) *commonv1.ResourceStatus {
	var reason, message string
	if c := resourcestatus.Condition(v.Status.Conditions, paasv1beta1.ConditionFunctionReady); c != nil {
		reason, message = c.Reason, c.Message
	}
	switch v.Status.Phase {
	case paasv1beta1.FunctionVersionReady:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, resourcestatus.ReasonOrDefault(reason, "Ready"), "")
	case paasv1beta1.FunctionVersionFailed:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, resourcestatus.ReasonOrDefault(reason, "Failed"), message)
	case paasv1beta1.FunctionVersionSuperseded:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Superseded", "")
	}
	return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resourcestatus.ReasonOrDefault(reason, "Pending"), message)
}

func containerToProto(c *paasv1beta1.FunctionContainerSpec) *functionv1.FunctionContainer {
	env := make([]*applicationv1.EnvVar, len(c.Env))
	for i, e := range c.Env {
		env[i] = &applicationv1.EnvVar{Name: e.Name, Value: e.Value}
	}
	return &functionv1.FunctionContainer{Command: c.Command, Args: c.Args, Env: env}
}

func containerFromProto(c *functionv1.FunctionContainer) paasv1beta1.FunctionContainerSpec {
	var env []paasv1beta1.EnvVar
	for _, e := range c.GetEnv() {
		env = append(env, paasv1beta1.EnvVar{Name: e.GetName(), Value: e.GetValue()})
	}
	return paasv1beta1.FunctionContainerSpec{Command: c.GetCommand(), Args: c.GetArgs(), Env: env}
}

func conditionsToProto(in []metav1.Condition) []*functionv1.FunctionCondition {
	var out []*functionv1.FunctionCondition
	for _, c := range in {
		out = append(out, &functionv1.FunctionCondition{Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message})
	}
	return out
}
