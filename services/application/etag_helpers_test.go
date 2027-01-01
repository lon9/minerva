package application_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

// updateApplication updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateApplication(t testing.TB, s *application.Service, ctx context.Context, in application.UpdateInput) (*paasv1beta1.Application, error) {
	if in.Resource.GetEtag() == "" {
		resource := &applicationv1.Application{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*applicationv1.Application)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetApplication(ctx, in.ProjectID, in.EnvironmentID, in.ApplicationID); errGet == nil {
			resource.Etag = etag.FromResourceVersion(current.ResourceVersion)
		}
		in.Resource = resource
	}
	return s.UpdateApplication(ctx, in)
}

// updateJob updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateJob(t testing.TB, s *application.JobService, ctx context.Context, in application.JobUpdateInput) (*paasv1beta1.Job, error) {
	if in.Resource.GetEtag() == "" {
		resource := &applicationv1.Job{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*applicationv1.Job)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetJob(ctx, in.ProjectID, in.EnvironmentID, in.JobID); errGet == nil {
			resource.Etag = etag.FromResourceVersion(current.ResourceVersion)
		}
		in.Resource = resource
	}
	return s.UpdateJob(ctx, in)
}
