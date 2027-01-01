package function_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
)

// updateFunction updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateFunction(t testing.TB, s *function.Service, ctx context.Context, in function.UpdateInput) (*paasv1beta1.Function, error) {
	if in.Resource.GetEtag() == "" {
		resource := &functionv1.Function{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*functionv1.Function)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetFunction(ctx, in.ProjectID, in.EnvironmentID, in.FunctionID); errGet == nil {
			resource.Etag = etag.FromResourceVersion(current.ResourceVersion)
		}
		in.Resource = resource
	}
	return s.UpdateFunction(ctx, in)
}
