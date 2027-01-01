package kv_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/kv"
)

// updateKVStore updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateKVStore(t testing.TB, s *kv.Service, ctx context.Context, in kv.UpdateInput) (*paasv1beta1.KVStore, error) {
	if in.Resource.GetEtag() == "" {
		resource := &kvv1.KVStore{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*kvv1.KVStore)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetKVStore(ctx, in.ProjectID, in.EnvironmentID, in.KVID); errGet == nil {
			resource.Etag = etag.FromResourceVersion(current.ResourceVersion)
		}
		in.Resource = resource
	}
	return s.UpdateKVStore(ctx, in)
}
