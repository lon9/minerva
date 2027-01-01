package function

import (
	"context"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// SourceResult is the inline source a FunctionVersion was built from.
type SourceResult struct {
	VersionID  string
	Runtime    string
	EntryPoint string
	Files      []paasv1beta1.InlineFile
}

// GetFunctionSource returns the inline source files of a version of a Function
// (ADR-0114): the one named by versionID, or, when empty, the version the
// Function is set to run. The files come from the Build the version refers to,
// so every version keeps its own source and a rollback restores the code too.
func (s *Service) GetFunctionSource(ctx context.Context, projectID, environmentID, functionID, versionID string) (SourceResult, error) {
	fn, err := s.GetFunction(ctx, projectID, environmentID, functionID)
	if err != nil {
		return SourceResult{}, err
	}
	if versionID == "" {
		versionID = fn.Spec.ActiveVersionRef
	}
	if versionID == "" {
		return SourceResult{}, fmt.Errorf("%w: the function has no active version", ErrNoInlineSource)
	}
	v, err := s.GetFunctionVersion(ctx, projectID, environmentID, versionID)
	if err != nil {
		return SourceResult{}, err
	}
	if v.Spec.FunctionRef != functionID {
		return SourceResult{}, ErrVersionNotFound
	}
	var b paasv1beta1.Build
	err = s.client.Get(ctx, types.NamespacedName{Namespace: v.Namespace, Name: v.Spec.BuildRef}, &b)
	if apierrors.IsNotFound(err) {
		return SourceResult{}, ErrBuildNotFound
	}
	if err != nil {
		return SourceResult{}, fmt.Errorf("function: get build %s: %w", v.Spec.BuildRef, err)
	}
	if b.Spec.Source.Type != paasv1beta1.BuildSourceInline || b.Spec.Source.Inline == nil {
		return SourceResult{}, fmt.Errorf("%w: version %s was not built from an inline source", ErrNoInlineSource, versionID)
	}
	return SourceResult{
		VersionID:  v.Name,
		Runtime:    buildEnvValue(b.Spec.BuildEnv, buildEnvRuntime),
		EntryPoint: v.Spec.EntryPoint,
		// A copy: the Build is a cached object other readers share.
		Files: slices.Clone(b.Spec.Source.Inline.Files),
	}, nil
}

func buildEnvValue(env []paasv1beta1.BuildEnvVar, name string) string {
	for _, e := range env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}
