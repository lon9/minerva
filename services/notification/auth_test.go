package notification

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

type fakeVerifier struct {
	identity tokenverify.Identity
	err      error
}

func (f fakeVerifier) VerifyIdentity(string) (tokenverify.Identity, error) {
	return f.identity, f.err
}

func ctxWithBearer(token string) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token))
}

func passHandler(ctx context.Context, req any) (any, error) {
	name, _ := serviceNameFromContext(ctx)
	return name, nil
}

func TestIngestAuthInterceptorRejectsMissingToken(t *testing.T) {
	interceptor := NewIngestAuthInterceptor(fakeVerifier{}, nil, nil)
	_, err := interceptor(context.Background(), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("code = %v, want Unauthenticated", status.Code(err))
	}
}

func TestIngestAuthInterceptorRejectsInvalidToken(t *testing.T) {
	interceptor := NewIngestAuthInterceptor(fakeVerifier{err: errors.New("bad token")}, nil, nil)
	_, err := interceptor(ctxWithBearer("garbage"), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("code = %v, want Unauthenticated", status.Code(err))
	}
}

func TestIngestAuthInterceptorRejectsNonTrustedServiceAccount(t *testing.T) {
	verifier := fakeVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		TrustedSystemService: false,
	}}
	interceptor := NewIngestAuthInterceptor(verifier, nil, nil)
	_, err := interceptor(ctxWithBearer("tok"), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied", status.Code(err))
	}
}

func TestIngestAuthInterceptorRejectsUserPrincipal(t *testing.T) {
	verifier := fakeVerifier{identity: tokenverify.Identity{
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "u-1"},
	}}
	interceptor := NewIngestAuthInterceptor(verifier, nil, nil)
	_, err := interceptor(ctxWithBearer("tok"), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied", status.Code(err))
	}
}

func TestIngestAuthInterceptorRejectsUnsupportedRequestType(t *testing.T) {
	verifier := fakeVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		TrustedSystemService: true,
		ServiceName:          "project",
	}}
	interceptor := NewIngestAuthInterceptor(verifier, nil, nil)
	_, err := interceptor(ctxWithBearer("tok"), "not a publish events request", nil, passHandler)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied", status.Code(err))
	}
}

func TestIngestAuthInterceptorPassesServiceNameToHandler(t *testing.T) {
	verifier := fakeVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		TrustedSystemService: true,
		ServiceName:          "project",
	}}
	interceptor := NewIngestAuthInterceptor(verifier, nil, nil)
	got, err := interceptor(ctxWithBearer("tok"), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if got != "project" {
		t.Fatalf("handler saw service name %q, want %q", got, "project")
	}
}

func TestIngestAuthInterceptorRejectsMalformedAuthorizationHeader(t *testing.T) {
	interceptor := NewIngestAuthInterceptor(fakeVerifier{}, nil, nil)
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Basic dXNlcjpwYXNz"))
	_, err := interceptor(ctx, &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("code = %v, want Unauthenticated", status.Code(err))
	}
}

func TestNewIngestAuthInterceptorPanicsOnNilVerifier(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewIngestAuthInterceptor(nil, ...): want a panic")
		}
	}()
	NewIngestAuthInterceptor(nil, nil, nil)
}

var _ grpc.UnaryServerInterceptor = NewIngestAuthInterceptor(fakeVerifier{}, nil, nil)

// A per-cluster service account (ADR-0098) carries a service group but no
// service name; its events are attributed to the group.
func TestIngestAuthInterceptorUsesServiceGroupWhenNoServiceName(t *testing.T) {
	verifier := fakeVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-wl2"},
		TrustedSystemService: true,
		ServiceGroup:         "build",
	}}
	interceptor := NewIngestAuthInterceptor(verifier, nil, nil)
	got, err := interceptor(ctxWithBearer("tok"), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if got != "build" {
		t.Fatalf("handler saw source %q, want %q", got, "build")
	}
}

// The group is what a service's accounts share, as in caller.ServiceIdentity and
// Storage's bucket namespace (ADR-0092). A workload cluster's build-controller is
// registered as build-<cluster> in the group "build": naming its events after the
// account would ask for "build-w1.notifications.receive", which no catalog has.
func TestIngestAuthInterceptorPrefersServiceGroupOverName(t *testing.T) {
	verifier := fakeVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-w1"},
		TrustedSystemService: true,
		ServiceName:          "build-w1",
		ServiceGroup:         "build",
	}}
	interceptor := NewIngestAuthInterceptor(verifier, nil, nil)
	got, err := interceptor(ctxWithBearer("tok"), &notificationv1.PublishEventsRequest{}, nil, passHandler)
	if err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if got != "build" {
		t.Fatalf("handler saw source %q, want %q", got, "build")
	}
}
