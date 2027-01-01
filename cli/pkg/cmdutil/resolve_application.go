package cmdutil

import (
	"context"
	"iter"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

// ResolveApplication turns an Application name or id into its id.
func ResolveApplication(ctx context.Context, c *application.Client, project, environment, ref string) (string, error) {
	return ResolveRef("Application", ref,
		func() iter.Seq2[*applicationv1.Application, error] {
			return c.ListApplications(ctx, project, environment)
		},
		(*applicationv1.Application).GetApplicationId, (*applicationv1.Application).GetName)
}
