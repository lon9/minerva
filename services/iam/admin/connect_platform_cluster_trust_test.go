package admin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

type fakeClusterTrust struct {
	gotToken string
	trust    workloadidentity.ClusterTrust
	err      error
}

func (f *fakeClusterTrust) Check(_ context.Context, token string) (workloadidentity.ClusterTrust, error) {
	f.gotToken = token
	return f.trust, f.err
}

func newClusterTrustPlatformServer(opts ...admin.PlatformServerOption) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{}, opts...)
}

func trustRequest(token string) *iamv1.CheckClusterTokenTrustRequest {
	return &iamv1.CheckClusterTokenTrustRequest{Token: token}
}

// A human Operator runs clusters verify, and so does its automation in CI.
func TestPlatformServer_CheckClusterTokenTrust_AnswersAnOperatorAndTrustedServices(t *testing.T) {
	for name, as := range map[string]func(*iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest{
		"operator": func(r *iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest {
			return withOperatorCallerHeaders(r)
		},
		"trusted service": func(r *iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest {
			return withTrustedServiceCallerHeaders(r, "sa-cluster-automation")
		},
	} {
		t.Run(name, func(t *testing.T) {
			checker := &fakeClusterTrust{trust: workloadidentity.ClusterTrust{ClusterID: "w3", Subject: "system:serviceaccount:default:default"}}
			s := newClusterTrustPlatformServer(admin.WithPlatformClusterTrust(checker))

			resp, err := s.CheckClusterTokenTrust(connecttest.WithRequest(t, context.Background(), as(trustRequest("tok"))))

			if err != nil {
				t.Fatalf("CheckClusterTokenTrust: %v", err)
			}
			if checker.gotToken != "tok" || resp.GetClusterId() != "w3" || resp.GetSubject() != "system:serviceaccount:default:default" {
				t.Fatalf("resp = %+v (token %q)", resp, checker.gotToken)
			}
		})
	}
}

func TestPlatformServer_CheckClusterTokenTrust_DeniesTenants(t *testing.T) {
	for name, as := range map[string]func(*iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest{
		"non-operator user": func(r *iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest {
			return withNonOperatorCallerHeaders(r)
		},
		"tenant account": func(r *iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest {
			return withServiceAccountCallerHeaders(r, "sa")
		},
		"no identity": func(r *iamv1.CheckClusterTokenTrustRequest) *iamv1.CheckClusterTokenTrustRequest {
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			checker := &fakeClusterTrust{}
			s := newClusterTrustPlatformServer(admin.WithPlatformClusterTrust(checker))

			_, err := s.CheckClusterTokenTrust(connecttest.WithRequest(t, context.Background(), as(trustRequest("tok"))))

			code := connect.CodeOf(err)
			if (code != connect.CodePermissionDenied && code != connect.CodeUnauthenticated) || checker.gotToken != "" {
				t.Fatalf("err = %v, checker got %q", err, checker.gotToken)
			}
		})
	}
}

// The caller runs the cluster, so it is told why. It is not Unauthenticated,
// which says that the caller's own credential was refused.
func TestPlatformServer_CheckClusterTokenTrust_MapsFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		token  string
		err    error
		code   connect.Code
		says   string
		unsaid string
	}{
		"no token":         {token: "", code: connect.CodeInvalidArgument},
		"too long a token": {token: strings.Repeat("a", 16<<10+1), code: connect.CodeInvalidArgument},
		"refused": {token: "tok", err: fmt.Errorf("%w: unknown issuer %q", workloadidentity.ErrUnauthenticated, "https://w3"),
			code: connect.CodeFailedPrecondition, says: "unknown issuer"},
		"a failure of IAM's own": {token: "tok", err: errors.New("postgres://secret@db is down"),
			code: connect.CodeInternal, unsaid: "postgres"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newClusterTrustPlatformServer(admin.WithPlatformClusterTrust(&fakeClusterTrust{err: tc.err}))

			_, err := s.CheckClusterTokenTrust(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(trustRequest(tc.token))))

			if connect.CodeOf(err) != tc.code {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(err), err, tc.code)
			}
			if tc.says != "" && !strings.Contains(err.Error(), tc.says) {
				t.Errorf("err = %v, want %q", err, tc.says)
			}
			if tc.unsaid != "" && strings.Contains(err.Error(), tc.unsaid) {
				t.Errorf("err = %v leaks %q", err, tc.unsaid)
			}
		})
	}
}

func TestPlatformServer_CheckClusterTokenTrust_IsUnimplementedWithoutWorkloadIdentity(t *testing.T) {
	_, err := newClusterTrustPlatformServer().CheckClusterTokenTrust(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(trustRequest("tok"))))

	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("err = %v, want Unimplemented", err)
	}
}
