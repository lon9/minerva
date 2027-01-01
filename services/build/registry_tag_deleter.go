package build

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

// registryTagClient is the subset of registryv1.RegistryServiceClient the
// deleter needs.
type registryTagClient interface {
	DeleteTag(ctx context.Context, in *registryv1.DeleteTagRequest, opts ...grpc.CallOption) (*registryv1.DeleteTagResponse, error)
}

// RegistryTagDeleter implements TagDeleter over registry-admin's DeleteTag. The
// call is authorized like any tenant's: build-controller's trusted ServiceAccount
// needs the registry.repositories.tagCleaner role on the project, which
// OnProjectServiceEnabled self-grants.
type RegistryTagDeleter struct {
	client registryTagClient
}

var _ TagDeleter = (*RegistryTagDeleter)(nil)

func NewRegistryTagDeleter(client registryTagClient) *RegistryTagDeleter {
	return &RegistryTagDeleter{client: client}
}

// DeleteTag removes one tag. A tag or repository that is already gone is a
// success: cleanup is retried and may run after the repository was deleted.
func (d *RegistryTagDeleter) DeleteTag(ctx context.Context, projectID, repository, tag string) error {
	_, err := d.client.DeleteTag(ctx, &registryv1.DeleteTagRequest{ProjectId: projectID, RepositoryName: repository, TagName: tag})
	if err != nil && status.Code(err) != codes.NotFound {
		return fmt.Errorf("registry delete tag %s/%s:%s: %w", projectID, repository, tag, err)
	}
	return nil
}
