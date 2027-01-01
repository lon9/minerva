package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
)

func TestConnectError_UnrecognizedErrorDoesNotLeakDetail(t *testing.T) {
	s := &Server{}
	secret := errors.New("pq: password authentication failed for user \"minerva\"")

	err := s.connectError(context.Background(), secret)

	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", code)
	}
	if strings.Contains(err.Error(), "password") {
		t.Fatalf("client-facing error leaks the underlying detail: %v", err)
	}
}

func TestConnectError_NilIsNil(t *testing.T) {
	if err := (&Server{}).connectError(context.Background(), nil); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestConnectError_takenRoleNameIsAlreadyExists(t *testing.T) {
	err := (&Server{}).connectError(context.Background(), fmt.Errorf("repo: create role: %w", repo.ErrRoleAlreadyExists))

	if code := connect.CodeOf(err); code != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", code)
	}
}

func TestConnectError_takenServiceAccountNameIsAlreadyExists(t *testing.T) {
	err := (&Server{}).connectError(context.Background(), fmt.Errorf("repo: create service account: %w", repo.ErrServiceAccountAlreadyExists))

	if code := connect.CodeOf(err); code != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", code)
	}
}
