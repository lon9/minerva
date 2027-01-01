package routing_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/services/routing"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func updateDomainReq(resource *routingv1.CustomDomain, paths ...string) *routingv1.UpdateCustomDomainRequest {
	return withCaller(&routingv1.UpdateCustomDomainRequest{
		ProjectId: testProject, CustomDomainId: "dom-1", Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	})
}

func TestServer_UpdateCustomDomain_PassesTheLabelsAndTranslatesTheResponse(t *testing.T) {
	view := sampleView()
	view.Labels = managedByStackA
	ops := &fakeDomainOps{view: view}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.UpdateCustomDomain(connecttest.WithRequest(t, context.Background(), updateDomainReq(&routingv1.CustomDomain{Labels: managedByStackA}, "labels")))

	require.NoError(t, err)
	require.Equal(t, managedByStackA, ops.gotLabels)
	require.Equal(t, testProject, ops.gotProj)
	require.Equal(t, "dom-1", ops.gotID)
	require.Equal(t, managedByStackA, resp.GetLabels())
}

func TestServer_UpdateCustomDomain_RejectsAMaskThatIsNotJustLabels(t *testing.T) {
	for name, paths := range map[string][]string{
		"empty":        nil,
		"hostname":     {"hostname"},
		"with labels":  {"labels", "hostname"},
		"unknown path": {"nope"},
		"wildcard":     {"*"},
	} {
		t.Run(name, func(t *testing.T) {
			ops := &fakeDomainOps{view: sampleView()}
			s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			_, err := s.UpdateCustomDomain(connecttest.WithRequest(t, context.Background(), updateDomainReq(&routingv1.CustomDomain{Labels: managedByStackA}, paths...)))

			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, ops.calls)
		})
	}
}

func TestServer_UpdateCustomDomain_AnEmptyLabelsResourceClearsTheLabels(t *testing.T) {
	ops := &fakeDomainOps{view: sampleView()}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.UpdateCustomDomain(connecttest.WithRequest(t, context.Background(), updateDomainReq(nil, "labels")))

	require.NoError(t, err)
	require.Empty(t, ops.gotLabels)
	require.Equal(t, 1, ops.calls)
}

func TestServer_CreateCustomDomain_PassesTheLabelsToTheService(t *testing.T) {
	ops := &fakeDomainOps{view: sampleView()}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.CreateCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.CreateCustomDomainRequest{
		ProjectId: testProject, Hostname: "www.example.com", Labels: managedByStackA,
	})))

	require.NoError(t, err)
	require.Equal(t, managedByStackA, ops.gotCreate.Labels)
}

func TestServer_UpdateCustomDomain_PassesTheRequestEtagAndMapsItsRefusals(t *testing.T) {
	ops := &fakeDomainOps{view: sampleView()}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	_, err := s.UpdateCustomDomain(connecttest.WithRequest(t, context.Background(), updateDomainReq(&routingv1.CustomDomain{Etag: "read-etag"}, "labels")))
	require.NoError(t, err)
	require.Equal(t, "read-etag", ops.gotEtag)
	require.NotEmpty(t, sampleDomainETag(t, s), "a response carries the etag")

	for refusal, code := range map[error]connect.Code{etag.ErrRequired: connect.CodeInvalidArgument, etag.ErrMismatch: connect.CodeAborted} {
		ops.err = refusal
		_, err := s.UpdateCustomDomain(connecttest.WithRequest(t, context.Background(), updateDomainReq(&routingv1.CustomDomain{}, "labels")))
		require.Equal(t, code, connect.CodeOf(err), "refusal %v", refusal)
	}
}

func sampleDomainETag(t *testing.T, s *routing.Server) string {
	t.Helper()
	resp, err := s.UpdateCustomDomain(connecttest.WithRequest(t, context.Background(), updateDomainReq(&routingv1.CustomDomain{Etag: "read-etag"}, "labels")))
	require.NoError(t, err)
	return resp.GetEtag()
}
