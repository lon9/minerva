package database_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/services/database"
)

// updateDatabase updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateDatabase(t testing.TB, s *database.Service, ctx context.Context, in database.UpdateInput) (*paasv1beta1.Database, error) {
	if in.Resource.GetEtag() == "" {
		resource := &databasev1.Database{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*databasev1.Database)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetDatabase(ctx, in.ProjectID, in.EnvironmentID, in.DatabaseID); errGet == nil {
			resource.Etag = etag.FromResourceVersion(current.ResourceVersion)
		}
		in.Resource = resource
	}
	return s.UpdateDatabase(ctx, in)
}
