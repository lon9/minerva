package registry

import (
	"context"
	"fmt"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// ImageUser is one running workload (an Application's Release or a Function's
// version) that uses an image.
type ImageUser struct {
	EnvironmentID string
	Kind          string
	WorkloadID    string
	VersionID     string
	Phase         string
}

// ImageUsage is who uses an image: the first few workloads and the exact total.
type ImageUsage struct {
	Users []ImageUser
	Total int
}

// ImageUsageChecker tells whether running workloads use an image, so a delete
// can be refused. digest is empty to ask about any image of the repository.
// An error means "could not tell"; callers must treat that as unsafe to delete.
type ImageUsageChecker interface {
	WorkloadsUsingImage(ctx context.Context, projectID, repository, digest string) (ImageUsage, error)
}

// ApplicationImageUsage asks Application Service (FindWorkloadsUsingImage),
// which searches every workload cluster.
type ApplicationImageUsage struct {
	client applicationv1.ApplicationPlatformServiceClient
}

// NewApplicationImageUsage wraps an ApplicationPlatformService client.
func NewApplicationImageUsage(c applicationv1.ApplicationPlatformServiceClient) *ApplicationImageUsage {
	return &ApplicationImageUsage{client: c}
}

func (a *ApplicationImageUsage) WorkloadsUsingImage(ctx context.Context, projectID, repository, digest string) (ImageUsage, error) {
	resp, err := a.client.FindWorkloadsUsingImage(ctx, &applicationv1.FindWorkloadsUsingImageRequest{
		ProjectId: projectID, Repository: repository, Digest: digest,
	})
	if err != nil {
		return ImageUsage{}, fmt.Errorf("registry: find releases using image: %w", err)
	}
	usage := ImageUsage{Total: int(resp.GetTotal())}
	for _, u := range resp.GetUsers() {
		usage.Users = append(usage.Users, ImageUser{
			EnvironmentID: u.GetEnvironmentId(), Kind: u.GetKind(), WorkloadID: u.GetWorkloadId(), VersionID: u.GetVersionId(), Phase: u.GetPhase(),
		})
	}
	return usage, nil
}
