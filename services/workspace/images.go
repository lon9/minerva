package workspace

import (
	"context"
	"slices"
	"strings"

	"github.com/distribution/reference"

	"github.com/lon9/minerva/pkg/imageref"
)

// Images says which images a workspace may run (ADR-0161 decision 6): the platform's fixed list,
// compared as written, and the repositories of the Project's own registry.
type Images struct {
	Platform []string
	// RegistryHost is the platform registry, empty when there is none.
	RegistryHost string
}

// ProjectPrefix is what the Project's own images start with, or "" without a registry.
func (i Images) ProjectPrefix(projectID string) string {
	if i.RegistryHost == "" {
		return ""
	}
	return i.RegistryHost + "/" + projectID + "/"
}

func (i Images) check(projectID, image string) error {
	if slices.Contains(i.Platform, image) {
		return nil
	}
	// Only the host as written counts: the reconciler puts this string in the Pod unchanged.
	if prefix := i.ProjectPrefix(projectID); prefix != "" && strings.HasPrefix(image, prefix) {
		owner, own, err := imageref.OwnRegistryProject(image, i.RegistryHost)
		if _, parseErr := reference.ParseNormalizedNamed(image); err == nil && parseErr == nil && own && owner == projectID {
			return nil
		}
	}
	allowed := strings.Join(i.Platform, ", ")
	if prefix := i.ProjectPrefix(projectID); prefix != "" {
		allowed = strings.TrimPrefix(allowed+", "+prefix+"<repository>", ", ")
	}
	if allowed == "" {
		allowed = "none: the platform operator has not allowed any image"
	}
	return invalidArgument("image %q is not allowed for a workspace; allowed: %s", image, allowed)
}

// ListImages returns what CreateWorkspace accepts for a Project.
func (s *Service) ListImages(_ context.Context, projectID string) (platform []string, projectPrefix string, err error) {
	if projectID == "" {
		return nil, "", invalidArgument("project_id must not be empty")
	}
	return slices.Clone(s.images.Platform), s.images.ProjectPrefix(projectID), nil
}
