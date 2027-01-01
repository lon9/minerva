package release

import (
	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/pkg/workloadspec"
)

const (
	// maxConfigRefLength is the DNS-1123 label ceiling; a ConfigRevision name is used as an object name.
	maxConfigRefLength = 63
	maxCanarySteps     = 20
	maxProbePath       = 1024
	maxProfileLength   = 63
	maxPort            = 65535
)

// validateScope checks the identifiers every operation takes. They become a
// Namespace name and label values, so a malformed one is refused up front.
func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

func validateReleaseID(id string) error {
	if !workloadid.Valid(workloadid.Release, id) {
		return invalidArgument("release_id is malformed")
	}
	return nil
}

func validateApplicationID(id string) error {
	if !workloadid.Valid(workloadid.Application, id) {
		return invalidArgument("application_id is malformed")
	}
	return nil
}

func validateBuildID(id string) error {
	if !workloadid.Valid(workloadid.Build, id) {
		return invalidArgument("build_id is malformed")
	}
	return nil
}

func validateCreate(in *CreateInput) error {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return err
	}
	if err := validateApplicationID(in.ApplicationID); err != nil {
		return err
	}
	if err := validateBuildID(in.BuildID); err != nil {
		return err
	}
	if in.ConfigRef != "" && (len(in.ConfigRef) > maxConfigRefLength || !idfmt.DNS1123Label.MatchString(in.ConfigRef)) {
		return invalidArgument("config_ref is malformed")
	}
	if err := validateContainer(in.Container); err != nil {
		return err
	}
	if in.RolloutStrategy.Type == "" {
		in.RolloutStrategy.Type = paasv1beta1.RolloutRollingUpdate
	}
	return validateRolloutStrategy(in.RolloutStrategy)
}

// validateKind applies the rules that depend on what the Application runs
// (ADR-0085, ADR-0177): a web Application needs the port traffic is routed to;
// a worker may declare one internal TCP port, and cannot be rolled out by
// shifting traffic.
func validateKind(kind paasv1beta1.ApplicationKind, in *CreateInput) error {
	if kind != paasv1beta1.ApplicationKindWorker {
		if in.Container.Port < 1 || in.Container.Port > maxPort {
			return invalidArgument("container.port must be between 1 and %d", maxPort)
		}
		return nil
	}
	if in.RolloutStrategy.Type != paasv1beta1.RolloutRollingUpdate {
		return invalidArgument("rollout_strategy.type must be RollingUpdate for a worker application")
	}
	// A worker need not speak HTTP, so an http probe is never allowed; a tcp probe
	// targets the container port, which a worker has only if it declared one.
	for field, p := range map[string]*paasv1beta1.ProbeSpec{"readiness_probe": in.Container.ReadinessProbe, "liveness_probe": in.Container.LivenessProbe} {
		if msg := workerProbeProblem(p, in.Container.Port != 0); msg != "" {
			return invalidArgument("container.%s.type %s", field, msg)
		}
	}
	return nil
}

// workerProbeProblem says why a worker cannot use p, or "" when it can.
func workerProbeProblem(p *paasv1beta1.ProbeSpec, hasPort bool) string {
	switch {
	case p == nil, p.Type == paasv1beta1.ProbeExec:
		return ""
	case p.Type == paasv1beta1.ProbeTCP && hasPort:
		return ""
	case p.Type == paasv1beta1.ProbeTCP:
		return "must be exec for a worker application without container.port"
	default:
		return "must be exec or tcp for a worker application (http is not allowed)"
	}
}

func validateContainer(c paasv1beta1.ContainerSpec) error {
	if c.Port < 0 || c.Port > maxPort {
		return invalidArgument("container.port must be between 1 and %d", maxPort)
	}
	if err := validateEnv(c.Env); err != nil {
		return err
	}
	if c.ReadinessProbe != nil {
		if err := validateProbe("readiness_probe", *c.ReadinessProbe); err != nil {
			return err
		}
	}
	if c.LivenessProbe != nil {
		return validateProbe("liveness_probe", *c.LivenessProbe)
	}
	return nil
}

func validateEnv(env []paasv1beta1.EnvVar) error {
	if err := workloadspec.ValidateEnv(env); err != nil {
		return invalidArgument("%s", err)
	}
	return nil
}

func validateProbe(field string, p paasv1beta1.ProbeSpec) error {
	switch p.Type {
	case paasv1beta1.ProbeHTTP:
		if p.Path == "" || p.Path[0] != '/' || len(p.Path) > maxProbePath {
			return invalidArgument("container.%s.path must be an absolute path for an http probe", field)
		}
	case paasv1beta1.ProbeExec:
		if len(p.Command) == 0 {
			return invalidArgument("container.%s.command is required for an exec probe", field)
		}
	case paasv1beta1.ProbeTCP:
	default:
		return invalidArgument("container.%s.type must be one of http, tcp or exec", field)
	}
	if p.InitialDelaySeconds < 0 || p.PeriodSeconds < 0 || p.FailureThreshold < 0 {
		return invalidArgument("container.%s timings must not be negative", field)
	}
	return nil
}

func validateRolloutStrategy(s paasv1beta1.RolloutStrategy) error {
	switch s.Type {
	case paasv1beta1.RolloutRollingUpdate:
		if len(s.CanarySteps) > 0 {
			return invalidArgument("rollout_strategy.canary_steps is only allowed for a canary rollout")
		}
		if s.Analysis != nil && s.Analysis.Enabled {
			return invalidArgument("rollout_strategy.analysis needs a canary rollout")
		}
	case paasv1beta1.RolloutCanary:
		if err := validateCanarySteps(s.CanarySteps); err != nil {
			return err
		}
	default:
		return invalidArgument("rollout_strategy.type must be RollingUpdate or Canary")
	}
	if s.Analysis != nil && len(s.Analysis.Profile) > maxProfileLength {
		return invalidArgument("rollout_strategy.analysis.profile is too long")
	}
	return nil
}

// validateCanarySteps requires 1..maxCanarySteps weights in (0,100], strictly
// ascending, which is what a traffic ramp means.
func validateCanarySteps(steps []paasv1beta1.CanaryStep) error {
	if len(steps) == 0 || len(steps) > maxCanarySteps {
		return invalidArgument("rollout_strategy.canary_steps must have between 1 and %d steps for a canary rollout", maxCanarySteps)
	}
	prev := int32(0)
	for _, st := range steps {
		if st.Weight <= prev || st.Weight > 100 {
			return invalidArgument("rollout_strategy.canary_steps weights must be strictly ascending within 1-100")
		}
		prev = st.Weight
	}
	return nil
}

// validateVolumeRollout refuses a Canary for an Application with a Volume: a canary runs the old
// and the new Pod side by side, and a ReadWriteOnce Volume has one holder (ADR-0176). The
// Orchestrator fails such a Release too; refusing it here tells the caller at once.
func validateVolumeRollout(app *paasv1beta1.Application, strategy paasv1beta1.RolloutStrategy) error {
	if len(app.Spec.Volumes) > 0 && strategy.Type == paasv1beta1.RolloutCanary {
		return invalidArgument("rollout_strategy.type: an Application with a volume cannot be rolled out as a Canary; use RollingUpdate")
	}
	return nil
}
