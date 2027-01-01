package build

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// permissionRegistryRepositoriesRead is the Registry permission that lets a
// project agent pull a project's repositories (ADR-0132). It is the Registry's
// key, not a Build permission, so it is spelled out here rather than imported.
const permissionRegistryRepositoriesRead = "registry.repositories.read"

// WithSharedRegistryImages enables the creation-time check for an existing_image
// that names another project's repository on the platform registry host
// (ADR-0132): the Build's project agent must be able to read it, which its
// owner grants by sharing. Without it, TriggerBuild does not ask IAM.
func WithSharedRegistryImages(registryHost string) ServerOption {
	return func(s *Server) {
		if h, err := NormalizeRegistryHost(registryHost); err == nil {
			s.sharedImageHost = h
		}
	}
}

// requireSharedImageReadable fails a Build whose existing_image belongs to
// another project that has not shared it, so the mistake shows at creation
// instead of as an ImagePullBackOff when the Release runs. The registry decides
// the same question again at pull time; this check only fails early.
func (s *Server) requireSharedImageReadable(ctx context.Context, projectID string, source paasv1beta1.BuildSource) error {
	if s.sharedImageHost == "" || source.Type != paasv1beta1.BuildSourceImage {
		return nil
	}
	owner, onOwnHost, err := OwnRegistryImageProject(source.ExistingImage, s.sharedImageHost)
	if err != nil {
		return s.connectError(ctx, err)
	}
	if !onOwnHost || owner == projectID {
		return nil
	}
	if err := validateOwnRegistryScope(source.ExistingImage, s.sharedImageHost, projectID); err != nil {
		return s.connectError(ctx, err)
	}
	if _, err := uuid.Parse(owner); err != nil {
		return s.connectError(ctx, invalidArgument("existing_image on the platform registry must start with a project id"))
	}
	resp, err := s.authz.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId:     owner,
		Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT, PrincipalId: projectID},
		PermissionKey: permissionRegistryRepositoriesRead,
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "build: check shared image permission failed", "project_id", projectID, "owner_project_id", owner, "error", err)
		return connect.NewError(connect.CodeUnavailable, "build: cannot check the image's sharing right now")
	}
	if !resp.GetAllowed() {
		return connect.NewError(connect.CodeFailedPrecondition,
			"build: the image is not shared with this project; its owner grants registry.repositories.puller to this project's agent")
	}
	return nil
}
