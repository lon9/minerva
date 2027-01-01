package build

import (
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/resourcestatus"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func buildToProto(b *paasv1beta1.Build) *buildv1.Build {
	out := &buildv1.Build{
		BuildId:               b.Name,
		ProjectId:             b.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:         b.Labels[paasv1beta1.LabelEnvironmentID],
		ApplicationId:         b.Spec.ApplicationRef,
		DestinationRepository: b.Spec.Destination.Repository,
		Source:                sourceToProto(b.Spec.Source),
		Builder:               builderToProto(b.Spec.Builder),
		TimeoutSeconds:        b.Spec.TimeoutSeconds,
		Status:                statusToProto(b),
		ImageRef:              b.Status.ImageRef,
		ResolvedCommit:        b.Status.ResolvedCommit,
		LogsRef:               b.Status.LogsRef,
		StartTime:             timeToProto(b.Status.StartTime),
		CompletionTime:        timeToProto(b.Status.CompletionTime),
		CreateTime:            timestamppb.New(b.CreationTimestamp.Time),
	}
	for _, c := range b.Status.Conditions {
		out.Conditions = append(out.Conditions, &buildv1.BuildCondition{
			Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	return out
}

func timeToProto(t *metav1.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(t.Time)
}

func sourceToProto(s paasv1beta1.BuildSource) *buildv1.BuildSource {
	switch s.Type {
	case paasv1beta1.BuildSourceGit:
		if s.Git == nil {
			return &buildv1.BuildSource{}
		}
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_Git{Git: &buildv1.GitSource{
			Url: s.Git.URL, Ref: s.Git.Ref, CredentialRef: s.Git.CredentialRef, ContextDir: s.Git.ContextDir, DockerfilePath: s.Git.DockerfilePath,
		}}}
	case paasv1beta1.BuildSourceTarball:
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_TarballObjectRef{TarballObjectRef: s.TarballObjectRef}}
	case paasv1beta1.BuildSourceImage:
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: s.ExistingImage}}
	case paasv1beta1.BuildSourceInline:
		// Names only: the code is read through GetFunctionSource, which is authorised
		// by function.sources.read, so the Build API is not a second way to read it
		// and a list of Builds stays small (ADR-0114).
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: inlineFilesToProto(s.Inline, false)}}}
	}
	return &buildv1.BuildSource{}
}

// InlineFilesToProto returns the files of an inline source with their content
// (nil when the source has none).
func InlineFilesToProto(inline *paasv1beta1.InlineSource) []*buildv1.InlineFile {
	return inlineFilesToProto(inline, true)
}

func inlineFilesToProto(inline *paasv1beta1.InlineSource, withContent bool) []*buildv1.InlineFile {
	if inline == nil {
		return nil
	}
	files := make([]*buildv1.InlineFile, 0, len(inline.Files))
	for _, f := range inline.Files {
		file := &buildv1.InlineFile{Path: f.Path}
		if withContent {
			file.Content = f.Content
		}
		files = append(files, file)
	}
	return files
}

// SourceFromProto is sourceFromProto for other services that start Builds.
func SourceFromProto(s *buildv1.BuildSource) (paasv1beta1.BuildSource, error) {
	return sourceFromProto(s)
}

// sourceFromProto maps the oneof to the CRD's type + field form. A request with
// no variant set is a caller mistake, reported as INVALID_ARGUMENT.
func sourceFromProto(s *buildv1.BuildSource) (paasv1beta1.BuildSource, error) {
	switch v := s.GetSource().(type) {
	case *buildv1.BuildSource_Git:
		return paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{
			URL: v.Git.GetUrl(), Ref: v.Git.GetRef(), CredentialRef: v.Git.GetCredentialRef(), ContextDir: v.Git.GetContextDir(), DockerfilePath: v.Git.GetDockerfilePath(),
		}}, nil
	case *buildv1.BuildSource_TarballObjectRef:
		return paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: v.TarballObjectRef}, nil
	case *buildv1.BuildSource_ExistingImage:
		return paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: v.ExistingImage}, nil
	case *buildv1.BuildSource_Inline:
		files := make([]paasv1beta1.InlineFile, 0, len(v.Inline.GetFiles()))
		for _, f := range v.Inline.GetFiles() {
			files = append(files, paasv1beta1.InlineFile{Path: f.GetPath(), Content: f.GetContent()})
		}
		return paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceInline, Inline: &paasv1beta1.InlineSource{Files: files}}, nil
	}
	return paasv1beta1.BuildSource{}, invalidArgument("source must be set to one of git, tarball_object_ref, existing_image or inline")
}

func builderToProto(b paasv1beta1.Builder) buildv1.Builder {
	switch b {
	case paasv1beta1.BuilderBuildpacks:
		return buildv1.Builder_BUILDER_BUILDPACKS
	case paasv1beta1.BuilderBuildKit:
		return buildv1.Builder_BUILDER_BUILDKIT
	}
	return buildv1.Builder_BUILDER_UNSPECIFIED
}

func builderFromProto(b buildv1.Builder) paasv1beta1.Builder {
	switch b {
	case buildv1.Builder_BUILDER_BUILDPACKS:
		return paasv1beta1.BuilderBuildpacks
	case buildv1.Builder_BUILDER_BUILDKIT:
		return paasv1beta1.BuilderBuildKit
	}
	return ""
}

// statusToProto reports a Build build-controller has not yet touched as
// IN_PROGRESS/Pending. A failed Build carries the reason and message of its
// Succeeded condition so the client can show why (ADR-0136).
func statusToProto(b *paasv1beta1.Build) *commonv1.ResourceStatus {
	cond := resourcestatus.Condition(b.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
	var reason, message string
	if cond != nil {
		reason, message = cond.Reason, cond.Message
	}
	switch b.Status.Phase {
	case paasv1beta1.BuildPhaseRunning:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Running", "")
	case paasv1beta1.BuildPhaseSucceeded:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, resourcestatus.ReasonOrDefault(reason, "Succeeded"), "")
	case paasv1beta1.BuildPhaseFailed:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, resourcestatus.ReasonOrDefault(reason, "Failed"), message)
	case paasv1beta1.BuildPhaseCancelled:
		// Deliberately not running (ADR-0136): neither a success nor a failure.
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Cancelled", "")
	}
	return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Pending", "")
}
