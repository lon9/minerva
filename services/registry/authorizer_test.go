package registry

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// fakeChecker allows a permission only for the exact (project, key) pairs in
// allow, and records every call so tests can assert nothing extra was asked.
type fakeChecker struct {
	allow map[[2]string]bool
	err   error
	calls [][2]string
	last  *iamv1.CheckPermissionRequest
}

func (f *fakeChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.calls = append(f.calls, [2]string{in.GetProjectId(), in.GetPermissionKey()})
	f.last = in
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.CheckPermissionResponse{Allowed: f.allow[[2]string{in.GetProjectId(), in.GetPermissionKey()}]}, nil
}

var testPrincipal = rbac.Principal{Type: rbac.PrincipalUser, ID: "user-1"}

func repoScope(repo, actions string) string {
	return "repository:" + testProjectID + "/" + repo + ":" + actions
}

func accessesOf(decisions []Decision) []Access {
	accesses := make([]Access, len(decisions))
	for i, d := range decisions {
		accesses[i] = d.Access
	}
	return accesses
}

func newTestAuthorizer(c *fakeChecker) *Authorizer {
	return NewAuthorizer(c, slog.New(slog.DiscardHandler))
}

func TestAuthorizerGrantsOnlyActionsTheCallerHasPermissionFor(t *testing.T) {
	tests := []struct {
		name  string
		allow map[[2]string]bool
		want  []string
	}{
		{"read and write", map[[2]string]bool{
			{testProjectID, PermissionRepositoriesRead}:  true,
			{testProjectID, PermissionRepositoriesWrite}: true,
		}, []string{"pull", "push"}},
		{"read only", map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true}, []string{"pull"}},
		{"write only (publisher role)", map[[2]string]bool{{testProjectID, PermissionRepositoriesWrite}: true}, []string{"push"}},
		{"nothing", nil, nil},
		{"delete permission alone grants no docker action", map[[2]string]bool{{testProjectID, PermissionRepositoriesDelete}: true}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			a := newTestAuthorizer(&fakeChecker{allow: tt.allow})

			// Act
			got, err := a.Authorize(context.Background(), testPrincipal, []string{repoScope("app", "pull,push")})

			// Assert
			want := []Access{{Type: "repository", Name: testProjectID + "/app", Actions: tt.want}}
			if err != nil || !reflect.DeepEqual(accessesOf(got), want) {
				t.Fatalf("Authorize = (%+v, %v), want %+v", got, err, want)
			}
		})
	}
}

func TestAuthorizerDropsInvalidScopesWithoutAskingIAM(t *testing.T) {
	// Arrange: a forged name must never reach CheckPermission, and is not echoed
	// into the signed token either (attacker-chosen text stays out of claims).
	checker := &fakeChecker{allow: map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true}}
	a := newTestAuthorizer(checker)
	bad := "repository:" + testProjectID + "/../other/app:pull"

	// Act
	got, err := a.Authorize(context.Background(), testPrincipal, []string{bad, "registry:catalog:*", "junk"})

	// Assert
	if err != nil || len(got) != 0 {
		t.Fatalf("Authorize = (%+v, %v), want no decisions", got, err)
	}
	if len(checker.calls) != 0 {
		t.Fatalf("CheckPermission called %v for invalid scopes, want none", checker.calls)
	}
}

func TestAuthorizerReportsAuthzOutageInsteadOfDenying(t *testing.T) {
	// Arrange: an IAM outage must not look like "permission denied" to the
	// client or the audit log (ADR-0012: fail closed, but visibly).
	a := newTestAuthorizer(&fakeChecker{err: errors.New("authz down")})

	// Act
	got, err := a.Authorize(context.Background(), testPrincipal, []string{repoScope("app", "pull,push")})

	// Assert
	if !errors.Is(err, ErrAuthzUnavailable) || got != nil {
		t.Fatalf("Authorize = (%+v, %v), want (nil, ErrAuthzUnavailable)", got, err)
	}
}

func TestAuthorizerChecksOnlyRequestedActionsAndPassesPrincipalType(t *testing.T) {
	// Arrange
	checker := &fakeChecker{allow: map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true}}
	a := newTestAuthorizer(checker)
	sa := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"}

	// Act
	if _, err := a.Authorize(context.Background(), sa, []string{repoScope("app", "pull")}); err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	// Assert
	if want := [][2]string{{testProjectID, PermissionRepositoriesRead}}; !reflect.DeepEqual(checker.calls, want) {
		t.Fatalf("calls = %v, want %v", checker.calls, want)
	}
	p := checker.last.GetPrincipal()
	if p.GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT || p.GetPrincipalId() != "sa-1" {
		t.Fatalf("principal = %v, want service account sa-1", p)
	}
}

func TestAuthorizerHandlesMultipleScopesIndependently(t *testing.T) {
	// Arrange
	a := newTestAuthorizer(&fakeChecker{allow: map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true}})

	// Act
	got, err := a.Authorize(context.Background(), testPrincipal, []string{repoScope("a", "pull"), repoScope("b", "push")})

	// Assert
	want := []Access{
		{Type: "repository", Name: testProjectID + "/a", Actions: []string{"pull"}},
		{Type: "repository", Name: testProjectID + "/b", Actions: nil},
	}
	if err != nil || !reflect.DeepEqual(accessesOf(got), want) {
		t.Fatalf("Authorize = (%+v, %v), want %+v", got, err, want)
	}
}

func TestAuthorizerDoesNotHonorAGrantOnAnotherProject(t *testing.T) {
	// Arrange: allowed on project A only; the scope names project B.
	const otherProject = "9b2c1d3e-0000-4000-8000-00000000000b"
	a := newTestAuthorizer(&fakeChecker{allow: map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true}})

	// Act
	got, err := a.Authorize(context.Background(), testPrincipal, []string{"repository:" + otherProject + "/app:pull"})

	// Assert
	if err != nil || len(got) != 1 || len(got[0].Access.Actions) != 0 {
		t.Fatalf("Authorize = (%+v, %v), want an entry with no actions", got, err)
	}
}
