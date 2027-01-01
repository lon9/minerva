package application_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// Every GitCredentialService RPC must reach requirePermission (INV-07).
func TestEveryGitCredentialRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*applicationv1connect.GitCredentialServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}

// Every GitHubAppService RPC must reach requirePermission (INV-07).
func TestEveryGitHubAppRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*applicationv1connect.GitHubAppServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}

// Every JobService RPC must reach requirePermission (INV-07).
func TestEveryJobRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*applicationv1connect.JobServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
