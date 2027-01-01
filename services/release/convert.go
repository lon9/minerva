package release

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/resourcestatus"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
)

func releaseToProto(r *paasv1beta1.Release) *releasev1.Release {
	out := &releasev1.Release{
		ReleaseId:         r.Name,
		ProjectId:         r.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:     r.Labels[paasv1beta1.LabelEnvironmentID],
		ApplicationId:     r.Spec.ApplicationRef,
		BuildId:           r.Spec.BuildRef,
		ConfigRef:         r.Spec.ConfigRef,
		Container:         containerToProto(r.Spec.Container),
		RolloutStrategy:   strategyToProto(r.Spec.RolloutStrategy),
		Status:            statusToProto(r),
		TrafficPercentage: r.Status.TrafficPercentage,
		CreateTime:        timestamppb.New(r.CreationTimestamp.Time),
	}
	for _, c := range r.Status.Conditions {
		out.Conditions = append(out.Conditions, &releasev1.ReleaseCondition{
			Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	return out
}

// statusToProto reports a Release the Orchestrator has not yet touched as
// IN_PROGRESS/AwaitingPromotion: until it is promoted nothing moves it, so the
// reason tells the user the next step (ADR-0136).
func statusToProto(r *paasv1beta1.Release) *commonv1.ResourceStatus {
	var reason, message string
	if cond := resourcestatus.Condition(r.Status.Conditions, paasv1beta1.ConditionReleaseReady); cond != nil {
		reason, message = cond.Reason, cond.Message
	}
	switch r.Status.Phase {
	case paasv1beta1.ReleasePhaseRollingOut:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resourcestatus.ReasonOrDefault(reason, "RollingOut"), message)
	case paasv1beta1.ReleasePhaseActive:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active", "")
	case paasv1beta1.ReleasePhaseSuperseded:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Superseded", "")
	case paasv1beta1.ReleasePhaseFailed:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, resourcestatus.ReasonOrDefault(reason, "Failed"), message)
	}
	return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "AwaitingPromotion", "Promote the Release to start the rollout.")
}

func containerToProto(c paasv1beta1.ContainerSpec) *releasev1.Container {
	out := &releasev1.Container{
		Port: c.Port, Command: c.Command, Args: c.Args,
		ReadinessProbe: probeToProto(c.ReadinessProbe),
		LivenessProbe:  probeToProto(c.LivenessProbe),
	}
	for _, e := range c.Env {
		out.Env = append(out.Env, &releasev1.EnvVar{Name: e.Name, Value: e.Value})
	}
	return out
}

func probeToProto(p *paasv1beta1.ProbeSpec) *releasev1.Probe {
	if p == nil {
		return nil
	}
	out := &releasev1.Probe{
		Path: p.Path, Command: p.Command,
		InitialDelaySeconds: p.InitialDelaySeconds, PeriodSeconds: p.PeriodSeconds, FailureThreshold: p.FailureThreshold,
	}
	switch p.Type {
	case paasv1beta1.ProbeHTTP:
		out.Type = releasev1.ProbeType_PROBE_TYPE_HTTP
	case paasv1beta1.ProbeTCP:
		out.Type = releasev1.ProbeType_PROBE_TYPE_TCP
	case paasv1beta1.ProbeExec:
		out.Type = releasev1.ProbeType_PROBE_TYPE_EXEC
	}
	return out
}

func strategyToProto(s paasv1beta1.RolloutStrategy) *releasev1.RolloutStrategy {
	out := &releasev1.RolloutStrategy{}
	switch s.Type {
	case paasv1beta1.RolloutRollingUpdate:
		out.Type = releasev1.RolloutType_ROLLOUT_TYPE_ROLLING_UPDATE
	case paasv1beta1.RolloutCanary:
		out.Type = releasev1.RolloutType_ROLLOUT_TYPE_CANARY
	}
	for _, st := range s.CanarySteps {
		out.CanarySteps = append(out.CanarySteps, &releasev1.CanaryStep{Weight: st.Weight})
	}
	if s.Analysis != nil {
		out.Analysis = &releasev1.RolloutAnalysis{Enabled: s.Analysis.Enabled, Profile: s.Analysis.Profile}
	}
	return out
}

// containerFromProto maps the request's container. A probe present with an
// unspecified type is a caller mistake, reported as INVALID_ARGUMENT.
func containerFromProto(c *releasev1.Container) (paasv1beta1.ContainerSpec, error) {
	out := paasv1beta1.ContainerSpec{Port: c.GetPort(), Command: c.GetCommand(), Args: c.GetArgs()}
	for _, e := range c.GetEnv() {
		out.Env = append(out.Env, paasv1beta1.EnvVar{Name: e.GetName(), Value: e.GetValue()})
	}
	var err error
	if out.ReadinessProbe, err = probeFromProto("readiness_probe", c.GetReadinessProbe()); err != nil {
		return out, err
	}
	out.LivenessProbe, err = probeFromProto("liveness_probe", c.GetLivenessProbe())
	return out, err
}

func probeFromProto(field string, p *releasev1.Probe) (*paasv1beta1.ProbeSpec, error) {
	if p == nil {
		return nil, nil
	}
	out := &paasv1beta1.ProbeSpec{
		Path: p.GetPath(), Command: p.GetCommand(),
		InitialDelaySeconds: p.GetInitialDelaySeconds(), PeriodSeconds: p.GetPeriodSeconds(), FailureThreshold: p.GetFailureThreshold(),
	}
	switch p.GetType() {
	case releasev1.ProbeType_PROBE_TYPE_HTTP:
		out.Type = paasv1beta1.ProbeHTTP
	case releasev1.ProbeType_PROBE_TYPE_TCP:
		out.Type = paasv1beta1.ProbeTCP
	case releasev1.ProbeType_PROBE_TYPE_EXEC:
		out.Type = paasv1beta1.ProbeExec
	default:
		return nil, invalidArgument("container.%s.type must be one of http, tcp or exec", field)
	}
	return out, nil
}

// strategyFromProto leaves Type empty when unset so CreateRelease can apply its default.
func strategyFromProto(s *releasev1.RolloutStrategy) (paasv1beta1.RolloutStrategy, error) {
	out := paasv1beta1.RolloutStrategy{}
	switch s.GetType() {
	case releasev1.RolloutType_ROLLOUT_TYPE_UNSPECIFIED:
	case releasev1.RolloutType_ROLLOUT_TYPE_ROLLING_UPDATE:
		out.Type = paasv1beta1.RolloutRollingUpdate
	case releasev1.RolloutType_ROLLOUT_TYPE_CANARY:
		out.Type = paasv1beta1.RolloutCanary
	default:
		return out, invalidArgument("rollout_strategy.type is not supported")
	}
	for _, st := range s.GetCanarySteps() {
		out.CanarySteps = append(out.CanarySteps, paasv1beta1.CanaryStep{Weight: st.GetWeight()})
	}
	if a := s.GetAnalysis(); a != nil {
		out.Analysis = &paasv1beta1.RolloutAnalysis{Enabled: a.GetEnabled(), Profile: a.GetProfile()}
	}
	return out, nil
}
