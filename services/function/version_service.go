package function

import (
	"context"
	"fmt"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	conditionVersionReady = "Ready"
	reasonBuildNotFound   = "BuildNotFound"
)

// CreateFunctionVersion creates an immutable FunctionVersion owned by its
// Function. The Build must have succeeded and be standalone (made for no
// Application). The version does not receive traffic until it is activated.
func (s *Service) CreateFunctionVersion(ctx context.Context, in CreateVersionInput) (*paasv1beta1.FunctionVersion, error) {
	if err := validateBuildID(in.BuildID); err != nil {
		return nil, err
	}
	if len(in.RequestID) > requestid.MaxLength {
		return nil, invalidArgument("request_id must be at most %d characters", requestid.MaxLength)
	}
	if err := validateVersionInput(in.EntryPoint, in.ConfigRef, in.Container); err != nil {
		return nil, err
	}
	fn, err := s.GetFunction(ctx, in.ProjectID, in.EnvironmentID, in.FunctionID)
	if err != nil {
		return nil, err
	}
	if err := s.checkBuild(ctx, fn.Namespace, in.BuildID); err != nil {
		return nil, err
	}
	name := workloadid.New(workloadid.FunctionVersion)
	if in.RequestID != "" {
		name = string(workloadid.FunctionVersion) + "-" + requestid.Suffix(in.ProjectID, in.EnvironmentID, in.FunctionID, in.BuildID, in.RequestID)
	}
	v := newFunctionVersion(name, fn, in)
	if err := s.client.Create(ctx, v); err != nil {
		if in.RequestID != "" && apierrors.IsAlreadyExists(err) {
			var first paasv1beta1.FunctionVersion
			if err := s.client.Get(ctx, types.NamespacedName{Namespace: v.Namespace, Name: name}, &first); err != nil {
				return nil, fmt.Errorf("function: get the version the first request created: %w", err)
			}
			return &first, nil
		}
		return nil, fmt.Errorf("function: create function version: %w", err)
	}
	if err := confirmBuildStillExists(ctx, s.client, v); err != nil {
		return nil, err
	}
	return v, nil
}

// newFunctionVersion builds the FunctionVersion object named name for fn.
func newFunctionVersion(name string, fn *paasv1beta1.Function, in CreateVersionInput) *paasv1beta1.FunctionVersion {
	return &paasv1beta1.FunctionVersion{
		Name:      name,
		Namespace: fn.Namespace,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelFunctionID:    fn.Name,
		},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: paasv1beta1.GroupVersion.String(), Kind: "Function", Name: fn.Name, UID: fn.UID,
		}},
		Spec: paasv1beta1.FunctionVersionSpec{
			FunctionRef: fn.Name,
			BuildRef:    in.BuildID,
			EntryPoint:  in.EntryPoint,
			Container:   in.Container,
			ConfigRef:   in.ConfigRef,
		},
	}
}

// checkBuild requires a succeeded, standalone Build: a Function's Build is made
// without an Application, and a version with no image could never start.
func (s *Service) checkBuild(ctx context.Context, namespace, buildID string) error {
	var b paasv1beta1.Build
	err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: buildID}, &b)
	if apierrors.IsNotFound(err) {
		return ErrBuildNotFound
	}
	if err != nil {
		return fmt.Errorf("function: get build %s: %w", buildID, err)
	}
	if b.Spec.ApplicationRef != "" {
		return invalidArgument("build_id belongs to an application")
	}
	if b.Status.Phase != paasv1beta1.BuildPhaseSucceeded || b.Status.ImageRef == "" {
		return ErrBuildNotSucceeded
	}
	return nil
}

// confirmBuildStillExists closes the window between checkBuild and Create in
// which the Build's retention GC (ADR-0083) may delete the Build. Re-reading
// after the Create means either the GC sees v, or this sees the deletion. A
// version whose Build is gone can never run, so it is marked Failed rather
// than left Pending.
func confirmBuildStillExists(ctx context.Context, c client.Client, v *paasv1beta1.FunctionVersion) error {
	var b paasv1beta1.Build
	err := c.Get(ctx, types.NamespacedName{Namespace: v.Namespace, Name: v.Spec.BuildRef}, &b)
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("function: re-check build %s after creating version %s: %w", v.Spec.BuildRef, v.Name, err)
	}
	v.Status.Phase = paasv1beta1.FunctionVersionFailed
	apimeta.SetStatusCondition(&v.Status.Conditions, metav1.Condition{
		Type:    conditionVersionReady,
		Status:  metav1.ConditionFalse,
		Reason:  reasonBuildNotFound,
		Message: "the build was deleted while the version was being created",
	})
	if err := c.Status().Update(ctx, v); err != nil {
		return fmt.Errorf("function: mark version %s failed after its build %s was deleted: %w", v.Name, v.Spec.BuildRef, err)
	}
	return ErrBuildNotFound
}

// GetFunctionVersion returns one FunctionVersion. An environment that belongs
// to another project is reported exactly like a missing version.
func (s *Service) GetFunctionVersion(ctx context.Context, projectID, environmentID, versionID string) (*paasv1beta1.FunctionVersion, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateVersionID(versionID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID, ErrVersionNotFound); err != nil {
		return nil, err
	}
	var v paasv1beta1.FunctionVersion
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: versionID}, &v)
	if apierrors.IsNotFound(err) {
		return nil, ErrVersionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("function: get function version %s: %w", versionID, err)
	}
	return &v, nil
}

// ListFunctionVersions pages through one Function's versions, newest first
// (creation time, then name, both descending).
func (s *Service) ListFunctionVersions(ctx context.Context, projectID, environmentID, functionID string, pageSize int, pageToken string) ([]paasv1beta1.FunctionVersion, string, error) {
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	fn, err := s.GetFunction(ctx, projectID, environmentID, functionID)
	if err != nil {
		return nil, "", err
	}
	var list paasv1beta1.FunctionVersionList
	if err := s.client.List(ctx, &list, client.InNamespace(fn.Namespace), client.MatchingLabels{paasv1beta1.LabelFunctionID: fn.Name}); err != nil {
		return nil, "", fmt.Errorf("function: list function versions: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return versionKey(&items[i]) > versionKey(&items[j]) })
	start := 0
	if after != "" {
		start = sort.Search(len(items), func(i int) bool { return versionKey(&items[i]) < after })
	}
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], pagetoken.EncodeName(versionKey(&items[limit-1])), nil
}

// versionKey orders versions by creation time with the name as a tie-break:
// Kubernetes timestamps have one-second resolution.
func versionKey(v *paasv1beta1.FunctionVersion) string {
	return fmt.Sprintf("%020d/%s", v.CreationTimestamp.Unix(), v.Name)
}

// ActivateFunctionVersion makes versionID the one the Function runs. Deploy and
// Rollback are the same rewrite of activeVersionRef; activating the version that
// is already active succeeds without a write.
func (s *Service) ActivateFunctionVersion(ctx context.Context, projectID, environmentID, functionID, versionID string) (*paasv1beta1.Function, error) {
	if err := validateVersionID(versionID); err != nil {
		return nil, err
	}
	fn, err := s.GetFunction(ctx, projectID, environmentID, functionID)
	if err != nil {
		return nil, err
	}
	v, err := s.GetFunctionVersion(ctx, projectID, environmentID, versionID)
	if err != nil {
		return nil, err
	}
	if v.Spec.FunctionRef != fn.Name {
		return nil, ErrVersionNotFound
	}
	if fn.Spec.ActiveVersionRef == versionID {
		return fn, nil
	}
	fn.Spec.ActiveVersionRef = versionID
	if err := s.client.Update(ctx, fn); err != nil {
		if apierrors.IsConflict(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("function: activate version %s of function %s: %w", versionID, functionID, err)
	}
	return fn, nil
}
