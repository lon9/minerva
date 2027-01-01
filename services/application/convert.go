package application

import (
	"errors"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resourcestatus"
	"github.com/lon9/minerva/pkg/workloadspec"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func applicationToProto(a *paasv1beta1.Application) *applicationv1.Application {
	out := &applicationv1.Application{
		ApplicationId:     a.Name,
		ProjectId:         a.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:     a.Labels[paasv1beta1.LabelEnvironmentID],
		DisplayName:       a.Spec.DisplayName,
		Scaling:           scalingToProto(a.Spec.Scaling),
		Resources:         workloadspec.ResourcesToProto(a.Spec.Resources),
		ActiveReleaseRef:  a.Spec.ActiveReleaseRef,
		CurrentReleaseRef: a.Status.CurrentReleaseRef,
		ReadyReplicas:     a.Status.ReadyReplicas,
		Suspended:         a.Spec.Suspended,
		Name:              a.Spec.Name,
		Hostname:          a.Status.Hostname,
		Kind:              kindToProto(a.Spec.Kind),
		AutoBuild:         autoBuildToProto(a.Spec.AutoBuild),
		AccessAuth:        accessAuthToProto(a),
		CreateTime:        timestamppb.New(a.CreationTimestamp.Time),
		Etag:              etag.FromResourceVersion(a.ResourceVersion),
		Labels:            managedlabel.Extract(a.Labels),
		Status:            statusToProto(a),
		Volumes:           volumeMountsToProto(a.Spec.Volumes),
	}
	for _, c := range a.Status.Conditions {
		out.Conditions = append(out.Conditions, &applicationv1.ApplicationCondition{
			Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	return out
}

// kindToProto maps a stored kind; an object without one (written before kind
// existed or by the API server default) is a web Application.
func kindToProto(k paasv1beta1.ApplicationKind) applicationv1.ApplicationKind {
	if k == paasv1beta1.ApplicationKindWorker {
		return applicationv1.ApplicationKind_APPLICATION_KIND_WORKER
	}
	return applicationv1.ApplicationKind_APPLICATION_KIND_WEB
}

// kindFromProto leaves UNSPECIFIED empty so CreateApplication applies the default.
func kindFromProto(k applicationv1.ApplicationKind) paasv1beta1.ApplicationKind {
	switch k {
	case applicationv1.ApplicationKind_APPLICATION_KIND_WEB:
		return paasv1beta1.ApplicationKindWeb
	case applicationv1.ApplicationKind_APPLICATION_KIND_WORKER:
		return paasv1beta1.ApplicationKindWorker
	}
	return ""
}

// accessAuthToProto reports the mode in effect: a web Application without
// settings is IAM (ADR-0122), and a worker is not exposed.
func accessAuthToProto(a *paasv1beta1.Application) applicationv1.ApplicationAuth {
	if a.Spec.Kind == paasv1beta1.ApplicationKindWorker {
		return applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED
	}
	if a.Spec.Access != nil && a.Spec.Access.Auth == paasv1beta1.ApplicationAuthPublic {
		return applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC
	}
	return applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM
}

// accessAuthFromProto leaves UNSPECIFIED empty so the service defaults or keeps it.
func accessAuthFromProto(a applicationv1.ApplicationAuth) paasv1beta1.ApplicationAuth {
	switch a {
	case applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM:
		return paasv1beta1.ApplicationAuthIAM
	case applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC:
		return paasv1beta1.ApplicationAuthPublic
	}
	return ""
}

func scalingToProto(p *paasv1beta1.ScalingPolicy) *applicationv1.ScalingPolicy {
	if p == nil {
		return nil
	}
	metric := applicationv1.ScalingMetric_SCALING_METRIC_UNSPECIFIED
	switch p.Metric {
	case paasv1beta1.ScalingMetricCPU:
		metric = applicationv1.ScalingMetric_SCALING_METRIC_CPU
	case paasv1beta1.ScalingMetricMemory:
		metric = applicationv1.ScalingMetric_SCALING_METRIC_MEMORY
	}
	return &applicationv1.ScalingPolicy{MinReplicas: p.MinReplicas, MaxReplicas: p.MaxReplicas, Metric: metric, TargetUtilization: p.TargetUtilization}
}

func scalingFromProto(p *applicationv1.ScalingPolicy) *paasv1beta1.ScalingPolicy {
	if p == nil {
		return nil
	}
	var metric paasv1beta1.ScalingMetric
	switch p.GetMetric() {
	case applicationv1.ScalingMetric_SCALING_METRIC_CPU:
		metric = paasv1beta1.ScalingMetricCPU
	case applicationv1.ScalingMetric_SCALING_METRIC_MEMORY:
		metric = paasv1beta1.ScalingMetricMemory
	}
	return &paasv1beta1.ScalingPolicy{MinReplicas: p.GetMinReplicas(), MaxReplicas: p.GetMaxReplicas(), Metric: metric, TargetUtilization: p.GetTargetUtilization()}
}

// resourcesFromProto parses Kubernetes quantity strings. A malformed quantity
// is the caller's mistake, so it is reported as ErrInvalidArgument.
func resourcesFromProto(r *applicationv1.ResourceRequirements) (*paasv1beta1.ResourceSpec, error) {
	spec, err := workloadspec.ResourcesFromProto(r)
	if errors.Is(err, workloadspec.ErrInvalidQuantity) {
		return nil, invalidArgument("%v", err)
	}
	return spec, err
}

// The API spells the build tool in lower case, as the CLI and manifests do; the
// CRD's enum is PascalCase (ADR-0184).
const (
	autoBuilderBuildpacks = "buildpacks"
	autoBuilderBuildKit   = "buildkit"
)

func autoBuilderToProto(b paasv1beta1.Builder) string {
	switch b {
	case paasv1beta1.BuilderBuildpacks:
		return autoBuilderBuildpacks
	case paasv1beta1.BuilderBuildKit:
		return autoBuilderBuildKit
	}
	return ""
}

// autoBuilderFromProto lower-cases an unknown name, so that it never matches a
// CRD value and validateAutoBuild refuses it.
func autoBuilderFromProto(name string) paasv1beta1.Builder {
	switch name {
	case autoBuilderBuildpacks:
		return paasv1beta1.BuilderBuildpacks
	case autoBuilderBuildKit:
		return paasv1beta1.BuilderBuildKit
	}
	return paasv1beta1.Builder(strings.ToLower(name))
}

func autoBuildToProto(a *paasv1beta1.AutoBuildSpec) *applicationv1.AutoBuildSettings {
	if a == nil {
		return nil
	}
	return &applicationv1.AutoBuildSettings{Enabled: a.Enabled, Url: a.URL, Builder: autoBuilderToProto(a.Builder), Branch: a.Branch, CredentialRef: a.CredentialRef, ContextDir: a.ContextDir, DockerfilePath: a.DockerfilePath}
}

func autoBuildFromProto(a *applicationv1.AutoBuildSettings) *paasv1beta1.AutoBuildSpec {
	if a == nil {
		return nil
	}
	return &paasv1beta1.AutoBuildSpec{Enabled: a.GetEnabled(), URL: a.GetUrl(), Builder: autoBuilderFromProto(a.GetBuilder()), Branch: a.GetBranch(), CredentialRef: a.GetCredentialRef(), ContextDir: a.GetContextDir(), DockerfilePath: a.GetDockerfilePath()}
}

// statusToProto derives the common status (ADR-0136): an Application being
// deleted is DELETING, otherwise it follows its Suspended/Degraded/Ready
// conditions.
func statusToProto(a *paasv1beta1.Application) *commonv1.ResourceStatus {
	if !a.DeletionTimestamp.IsZero() {
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting", "")
	}
	return resourcestatus.FromConditions(a.Status.Conditions, a.Spec.Suspended)
}
